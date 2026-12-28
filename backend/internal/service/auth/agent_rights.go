// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"

	zlog "github.com/rs/zerolog/log"
)

const (
	// ErrAgentNotOwner refuses an agent what only the account's own person may
	// do, while others can work in the account: whoever among them gave the
	// agent its task would have done it through the agent.
	ErrAgentNotOwner err = "several people work in this account, so an agent cannot do this: the account's own person does it in the app"
	// ErrAgentRightsUnknown is a question the add-on did not answer: no yes,
	// and no no either.
	ErrAgentRightsUnknown err = "cannot tell what an agent may do in this account right now, try again"
)

// AgentRights says whether an agent has the rights of the account's own person,
// or a member's only. It is asked at every call, so it follows who works in the
// account for agents that already run.
type AgentRights struct {
	shared func(ctx context.Context, accountID int64) (bool, error)
}

// NewAgentRights asks shared whether anyone besides an account can work on it;
// nil says nobody can.
func NewAgentRights(shared func(ctx context.Context, accountID int64) (bool, error)) *AgentRights {
	return &AgentRights{shared: shared}
}

// Own is nil when the calling agent may do what only the person whose account
// accountID is may: ErrAgentNotOwner when its token was made for a member or
// others work in the account, ErrAgentRightsUnknown with no answer. A nil
// AgentRights knows of no others.
func (r *AgentRights) Own(ctx context.Context, accountID int64) error {
	if MemberOf(ctx) != "" {
		return ErrAgentNotOwner
	}
	if r == nil || r.shared == nil {
		return nil
	}
	shared, err := AskAddOn(ctx, askWait, func(ctx context.Context) (bool, error) { return r.shared(ctx, accountID) })
	if err != nil {
		zlog.Error().Err(err).Msg("could not ask whether others work in an account: its agents have a member's rights until it answers")
		return ErrAgentRightsUnknown
	}
	if shared {
		return ErrAgentNotOwner
	}
	return nil
}
