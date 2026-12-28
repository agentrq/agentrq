// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/golang-jwt/jwt/v5"
)

// Member is who an agent's token is made for while they work on an account that
// is not their own: their id in base62. Empty, or the account's own id, is the
// account itself.
type Member string

// Members says whether what was made for a member still holds.
type Members interface {
	// Check is nil while member may work on account: ErrAccountNotAllowed when
	// they may not, ErrUnavailable with no answer.
	Check(ctx context.Context, member, account string) error
	// Gone closes its channel once they no longer may.
	Gone(ctx context.Context, member, account string) <-chan struct{}
}

// memberKeyLabel derives the key a member's token is signed with, and a
// numbered one. A key of its own, so a server that knows nothing of them refuses
// them instead of serving the whole account, or a token since ended.
const memberKeyLabel = "agentrq member token"

// signAgent signs an agent's token for claims' account, and for by.
func (s *tokenService) signAgent(claims Claims, by Member) (string, error) {
	key := s.mcpSecret
	if by != "" && string(by) != claims.Subject {
		claims.Member, key = string(by), s.memberKey
	}
	if claims.Number > 0 {
		key = s.memberKey
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
}

// ValidateAgentToken is ValidateToken for the doors a member's token opens: it
// takes one too, while the member may still work on its account.
func (s *tokenService) ValidateAgentToken(ctx context.Context, tokenStr string) (*Claims, error) {
	claims, err := s.AgentClaimsUnasked(tokenStr)
	if err != nil || claims.Member == "" {
		return claims, err
	}
	if s.members == nil {
		return nil, ErrAccountNotAllowed
	}
	if err := s.members.Check(ctx, claims.Member, claims.Subject); err != nil {
		return nil, err
	}
	return claims, nil
}

// AgentClaimsUnasked reads a token ValidateAgentToken takes without asking
// about its member: only to watch, with MemberGone, a connection it let in.
func (s *tokenService) AgentClaimsUnasked(tokenStr string) (*Claims, error) {
	claims, err := s.agentClaims(tokenStr)
	if err == nil && s.retired(claims) {
		return nil, errInvalidToken
	}
	return claims, err
}

// agentClaims reads an agent's token signed with either key.
func (s *tokenService) agentClaims(tokenStr string) (*Claims, error) {
	claims, err := s.ValidateToken(tokenStr)
	if !errors.Is(err, jwt.ErrTokenSignatureInvalid) {
		return claims, err
	}
	members, merr := s.validate(s.memberKey, tokenStr)
	switch {
	case errors.Is(merr, jwt.ErrTokenSignatureInvalid):
		return nil, err
	case merr != nil:
		return nil, merr
	case members.Member == members.Subject || members.Member == "" && members.Number == 0:
		return nil, errInvalidToken
	}
	return members, nil
}

// WhileMember is ctx, done as well once the member claims name may no longer
// work on their account: for what stays open, such as an event stream. Call the
// returned func when it closes.
func WhileMember(ctx context.Context, tokens TokenService, claims *Claims) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	if gone := tokens.MemberGone(ctx, claims); gone != nil {
		go func() {
			// Closed as well: nothing would ask about it any more.
			defer recovery.Log("watching a member's open stream", cancel)
			select {
			case <-gone:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}

// MemberGone closes its channel once the member claims name may no longer work
// on their account, or once the number of a launched agent's token is raised;
// nil for a token nothing ends.
func (s *tokenService) MemberGone(ctx context.Context, claims *Claims) <-chan struct{} {
	switch {
	case claims == nil:
		return nil
	case claims.Member != "":
		if s.members == nil {
			return nil
		}
		return s.members.Gone(ctx, claims.Member, claims.Subject)
	case claims.ByHand || s.numbers == nil:
		return nil
	}
	return s.numbers.Raised(claims.Subject, claims.Number)
}

// MemberOf is who the token of the agent calling was made for, empty for the
// account's own.
func MemberOf(ctx context.Context) Member {
	claims, _ := ctx.Value(CtxKeyMCPClaims).(*Claims)
	if claims == nil {
		return ""
	}
	return Member(claims.Member)
}
