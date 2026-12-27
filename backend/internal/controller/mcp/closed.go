// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// What a closed account's agent gets: see addon.ClosedAccounts.

// openMethods are what it still does, connecting and hearing what the server
// has, beside sending notifications: a permission it asks for is recorded, for
// its person to answer once the account is open.
var openMethods = map[string]bool{
	"initialize":            true,
	"server/discover":       true,
	"ping":                  true,
	"tools/list":            true,
	"prompts/list":          true,
	"logging/setLevel":      true,
	"resources/unsubscribe": true,
}

// ClosedMiddleware refuses a closed account's agent every other method, saying
// message. Its connection stays, and a request already open goes on.
func ClosedMiddleware(closed func(context.Context) bool, message string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if openMethods[method] || strings.HasPrefix(method, "notifications/") || !closed(ctx) {
				return next(ctx, method, req)
			}
			// As a tool's own answer, so the agent reads why.
			if method == "tools/call" {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}, nil
			}
			return nil, errors.New(message)
		}
	}
}

// SetClosed gives the server whether its workspace's account is closed, as it
// is now. While it is, its agent is sent nothing, is answered nothing by
// itself, and is refused message. Called before the server is handed out,
// never after.
func (ps *WorkspaceServer) SetClosed(closed func() bool, message string) {
	ps.accountClosed = closed
	ps.mcpServer.AddReceivingMiddleware(ClosedMiddleware(func(context.Context) bool { return closed() }, message))
}

func (ps *WorkspaceServer) closedAccount() bool {
	return ps.accountClosed != nil && ps.accountClosed()
}
