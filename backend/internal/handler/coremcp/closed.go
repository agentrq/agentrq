// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
)

// setClosed refuses a closed account's app everything but connecting. Called
// once the server's other middlewares are added, so this is the outermost.
func (s *WorkspaceServer) setClosed(c *oauthconsent.Closed) {
	if c == nil {
		return
	}
	s.server.AddReceivingMiddleware(mcpevent.ClosedMiddleware(func(ctx context.Context) bool {
		return c.Account(getUserID(ctx))
	}, c.Message))
}
