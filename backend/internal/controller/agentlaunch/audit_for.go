// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"

	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
)

// auditedFor starts the audit line of a launch made under ctx for the account
// userID (base62): ctx's client names the account, or this does when it has
// none, so user_id is written once.
func auditedFor(ctx context.Context, a audit.Action, userID string) *zerolog.Event {
	if c, ok := audit.ClientFromContext(ctx); ok && c.UserID != "" {
		return audit.SuccessFromContext(ctx, a)
	}
	return audit.SuccessFromContext(ctx, a).Str("user_id", userID)
}
