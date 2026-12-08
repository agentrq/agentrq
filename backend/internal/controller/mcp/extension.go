// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// ExtraTool is an action tool added to a workspace's server from outside
// this package. It is listed, run and helped with like the server's own.
type ExtraTool struct {
	Name        string
	Summary     string
	Description string
	Annotations *mcp.ToolAnnotations
	Actions     []ToolAction
}

// Extension is what is added to a workspace's server. Empty, it adds nothing.
type Extension struct {
	Tools []ExtraTool
	// WorkspaceToolDescription and WorkspaceGetSummary replace the workspace
	// tool's description and its get action's summary, when set.
	WorkspaceToolDescription string
	WorkspaceGetSummary      string
	// WorkspaceGet is appended to what workspace get answers.
	WorkspaceGet func(ctx context.Context) string
}

// Extend adds e to the server. It is called before the server is served.
func (ps *WorkspaceServer) Extend(e Extension) {
	ps.extension = e
	ps.addWorkspaceTool(ps.mcpServer)
	for _, t := range e.Tools {
		mcp.AddTool(ps.mcpServer, &mcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			Annotations: t.Annotations,
			InputSchema: ActionInputSchema[WorkspaceParams](t.Actions),
		}, func(ctx context.Context, req *mcp.CallToolRequest, p WorkspaceParams) (*mcp.CallToolResult, any, error) {
			return ps.runTool(ctx, req, t.Name, t.Actions, p.Action, p.Payload)
		})
	}
	// Served again, now with the rows and references of e's tools.
	ps.serveBuiltinSkills(ps.mcpServer)
}

// workspaceGetMore is what an extension adds to workspace get.
func (ps *WorkspaceServer) workspaceGetMore(ctx context.Context) string {
	if ps.extension.WorkspaceGet == nil {
		return ""
	}
	return ps.extension.WorkspaceGet(ctx)
}

// OwnerID is the workspace owner's id.
func (ps *WorkspaceServer) OwnerID() int64 { return ps.ownerID() }

// WorkspaceID is the server's workspace.
func (ps *WorkspaceServer) WorkspaceID() int64 { return ps.workspaceID }

// ContentID is the workspace whose shares and files this one uses: its
// parent, for a fork.
func (ps *WorkspaceServer) ContentID() int64 { return ps.contentID() }

// CountToolCall records a call of the named tool, as the server's own do.
func (ps *WorkspaceServer) CountToolCall(ctx context.Context, req *mcp.CallToolRequest, name string) {
	ps.emitTelemetry(ctx, ActionMCPToolCall, name, clientIdentityFromRequest(req))
}

// AsAgent is ctx as the agent behind the call: from MCP, in this workspace,
// on the task its session works on.
func (ps *WorkspaceServer) AsAgent(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	ctx = entity.WithAgentWorkspace(ctx, ps.workspaceID)
	taskID, _ := ps.resolveTaskID(ctx, sessionIDOf(req), "")
	return ps.withTaskAgent(ctx, req, taskID)
}

// CallerTask is the task the call's session works on, if any.
func (ps *WorkspaceServer) CallerTask(ctx context.Context, req *mcp.CallToolRequest) (entity.Task, bool) {
	taskID, ok := ps.resolveTaskID(ctx, sessionIDOf(req), "")
	if !ok || ps.getTask == nil {
		return entity.Task{}, false
	}
	t, err := ps.getTask(ctx, taskID)
	return t, err == nil
}

// sessionIDOf is the MCP session a call came on, if any.
func sessionIDOf(req *mcp.CallToolRequest) string {
	if req == nil || req.GetSession() == nil {
		return ""
	}
	return req.GetSession().ID()
}
