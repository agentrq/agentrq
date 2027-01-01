// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"errors"
	"testing"
)

// memberList answers for members with no.
type memberList struct {
	no   error
	gone chan struct{}
}

func (m memberList) Check(context.Context, string, string) error          { return m.no }
func (m memberList) Gone(context.Context, string, string) <-chan struct{} { return m.gone }

func TestAMembersToken(t *testing.T) {
	ctx := context.Background()
	gone := map[string]bool{}
	service := func(members Members) TokenService {
		return NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m", Members: members,
			AccountDeleted: func(id string) bool { return gone[id] }})
	}
	s := service(memberList{})
	mint := func(by Member) string {
		t.Helper()
		token, err := s.CreateMCPToken("acct", by, "ws", "access")
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	// The account's own, however it is named, is what it was.
	for _, by := range []Member{"", "acct"} {
		claims, err := s.ValidateAgentToken(ctx, mint(by))
		if err != nil || claims.Member != "" || s.MemberGone(ctx, claims) != nil {
			t.Errorf("by %q: %+v %v", by, claims, err)
		}
		if _, err := s.ValidateToken(mint(by)); err != nil {
			t.Errorf("by %q: %v", by, err)
		}
	}

	theirs := mint("bob")
	claims, err := s.ValidateAgentToken(ctx, theirs)
	if err != nil || claims.Subject != "acct" || claims.Member != "bob" {
		t.Fatalf("a member's: %+v %v", claims, err)
	}
	if _, err := s.ValidateToken(theirs); err == nil {
		t.Error("a member's token read as the account's own")
	}
	for name, members := range map[string]Members{"nobody to ask": nil, "removed": memberList{no: ErrAccountNotAllowed}} {
		if _, err := service(members).ValidateAgentToken(ctx, theirs); !errors.Is(err, ErrAccountNotAllowed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := service(memberList{no: ErrUnavailable}).ValidateAgentToken(ctx, theirs); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no answer: %v", err)
	}
	gone["bob"] = true
	if _, err := s.ValidateAgentToken(ctx, theirs); !errors.Is(err, ErrAccountDeleted) {
		t.Errorf("a deleted member: %v", err)
	}

	for name, token := range map[string]string{
		"not a token": "nonsense",
		"another secret's": func() string {
			token, _ := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "other"}).CreateMCPToken("acct", "bob", "ws", "access")
			return token
		}(),
	} {
		if claims, err := s.ValidateAgentToken(ctx, token); err == nil {
			t.Errorf("%s: read as %+v", name, claims)
		}
	}
}

func TestWhileMember(t *testing.T) {
	gone := make(chan struct{})
	s := NewTokenService(TokenConfig{APISecret: "a", MCPSecret: "m", Members: memberList{gone: gone}})
	member := &Claims{Member: "bob"}

	ctx, stop := WhileMember(context.Background(), s, &Claims{})
	if ctx.Err() != nil {
		t.Error("the account's own ended")
	}
	stop()

	ctx, stop = WhileMember(context.Background(), s, member)
	defer stop()
	if ctx.Err() != nil {
		t.Error("ended while a member")
	}
	close(gone)
	<-ctx.Done()

	if MemberOf(context.Background()) != "" {
		t.Error("nobody's call names a member")
	}
	if got := MemberOf(context.WithValue(context.Background(), CtxKeyMCPClaims, member)); got != "bob" {
		t.Errorf("MemberOf = %q", got)
	}
}
