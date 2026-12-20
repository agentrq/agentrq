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

// auditedFor starts the audit line of a write made under ctx for the account
// userID: ctx's client names the account, or this does when it has none (the
// server's own work), so user_id is written once.
func auditedFor(ctx context.Context, a audit.Action, userID int64) *zerolog.Event {
	if c, ok := audit.ClientFromContext(ctx); ok && c.UserID != "" {
		return audit.SuccessFromContext(ctx, a)
	}
	return audit.SuccessFromContext(ctx, a).Str("user_id", monoflake.ID(userID).String())
}
