// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"

	"github.com/mustafaturan/monoflake"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// setClosed refuses a closed account's app what the controller turns down.
// Called once the server's other middlewares are added, so this is the
// outermost.
func (s *WorkspaceServer) setClosed(c ClosedAccounts) {
	if c == nil {
		return
	}
	s.closing = c
	s.server.AddReceivingMiddleware(mcpevent.ClosedMiddleware(func(ctx context.Context, method string) *entity.AccountClosed {
		return c.RefusesMethod(monoflake.IDFromBase62(getUserID(ctx)).Int64(), method)
	}))
}

// endWhenClosed ends a listen once its caller's account is closed, as the web
// app's live events end.
func (s *WorkspaceServer) endWhenClosed(ctx context.Context, end context.CancelFunc) {
	if s.closing == nil {
		return
	}
	closed := s.closing.Watch(ctx, monoflake.IDFromBase62(getUserID(ctx)).Int64())
	recovery.Go("coremcp: ending a closed account's listen", func() {
		select {
		case <-closed:
			end()
		case <-ctx.Done():
		}
	})
}
