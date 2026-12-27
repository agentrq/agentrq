// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"

	"github.com/mustafaturan/monoflake"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// setClosed refuses a closed account's app what the controller turns down.
// Called once the server's other middlewares are added, so this is the
// outermost.
func (s *WorkspaceServer) setClosed(c mcpevent.Closing) {
	if c == nil {
		return
	}
	s.server.AddReceivingMiddleware(mcpevent.ClosedMiddleware(func(ctx context.Context, method string) *entity.AccountClosed {
		return c.RefusesMethod(monoflake.IDFromBase62(getUserID(ctx)).Int64(), method)
	}))
}
