// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
)

// auditOwnedWrite starts the audit line of a write to a record of the account
// userID owns, done by the client ctx carries: the owner is named when the
// client names nobody (the server's own work), never twice.
func auditOwnedWrite(ctx context.Context, a audit.Action, userID int64) *zerolog.Event {
	e := audit.SuccessFromContext(ctx, a)
	if c, ok := audit.ClientFromContext(ctx); !ok || c.UserID == "" {
		e = e.Str("user_id", monoflake.ID(userID).String())
	}
	return e
}
