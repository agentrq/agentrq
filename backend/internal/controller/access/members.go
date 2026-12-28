// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package access

import (
	"context"
	"errors"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// Members answers for what was made for a member, such as their agents'
// tokens: it holds while their session would, on the same account. Until Use,
// nothing made for one does.
type Members struct {
	authn    auth.Authenticator
	accounts Accounts
}

// NewMembers answers no until Use.
func NewMembers() *Members { return &Members{} }

// Use gives it who to ask. Call it before the server serves.
func (m *Members) Use(authn auth.Authenticator, accounts Accounts) {
	m.authn, m.accounts = authn, accounts
}

// Check is auth.Members.
func (m *Members) Check(ctx context.Context, member, account string) error {
	if m.authn == nil {
		return auth.ErrAccountNotAllowed
	}
	who, err := identityOf(ctx, m.accounts, monoflake.IDFromBase62(member).Int64())
	switch {
	case errors.Is(err, entity.ErrNotFound):
		return auth.ErrAccountNotAllowed
	// No answer about who they are is no answer, not a no.
	case err != nil:
		return fmt.Errorf("%w: %w", auth.ErrUnavailable, err)
	}
	who.Account = account
	return m.authn.Recheck(ctx, who)
}

// Gone is auth.Members.
func (m *Members) Gone(ctx context.Context, member, account string) <-chan struct{} {
	if m.authn == nil {
		return nil
	}
	return KeptOut(m.authn, m.accounts)(ctx, monoflake.IDFromBase62(member).Int64(), monoflake.IDFromBase62(account).Int64())
}
