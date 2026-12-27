// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Closing is the closed accounts, as an MCP server asks of them: see
// closedaccounts.Accounts.
type Closing interface {
	Closed(userID int64) bool
	RefusesMethod(userID int64, method string) *entity.AccountClosed
	// Watch is closed once the account is.
	Watch(ctx context.Context, userID int64) <-chan struct{}
}

// ClosedMiddleware answers what refused turns down with its message.
func ClosedMiddleware(refused func(ctx context.Context, method string) *entity.AccountClosed) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			no := refused(ctx, method)
			if no == nil {
				return next(ctx, method, req)
			}
			// As a tool's own answer, so the agent reads why.
			if method == "tools/call" {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: no.Message}}}, nil
			}
			return nil, errors.New(no.Message)
		}
	}
}

// SetClosed gives the server the closed accounts and its workspace's owner.
// While that account is closed, its agent is sent nothing, is answered nothing
// by itself, and is refused. Called before the server is handed out, never
// after.
func (ps *WorkspaceServer) SetClosed(c Closing, ownerID int64) {
	ps.accountClosed = func() bool { return c.Closed(ownerID) }
	ps.accountClosing = func(ctx context.Context) <-chan struct{} { return c.Watch(ctx, ownerID) }
	ps.mcpServer.AddReceivingMiddleware(ClosedMiddleware(func(_ context.Context, method string) *entity.AccountClosed {
		return c.RefusesMethod(ownerID, method)
	}))
}

// AccountClosed is whether the workspace's account is closed.
func (ps *WorkspaceServer) AccountClosed() bool {
	return ps.accountClosed != nil && ps.accountClosed()
}

// AccountClosing is closed once the workspace's account is, until ctx ends; nil
// where no account is closed.
func (ps *WorkspaceServer) AccountClosing(ctx context.Context) <-chan struct{} {
	if ps.accountClosing == nil {
		return nil
	}
	return ps.accountClosing(ctx)
}
