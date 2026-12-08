// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"slices"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Tool is an action tool added to the server from outside this package,
// with the line the setup page lists it with.
type Tool struct {
	mcpevent.ExtraTool
	Setup string
}

// Extension is what is added to the server. Empty, it adds nothing.
type Extension struct {
	Tools []Tool
	// Instructions is a line of the instructions' list of tools.
	Instructions string
	// EventIssues is what an event's listTasks adds as its issues; nil adds
	// none.
	EventIssues func(ctx context.Context, userID, eventID int64) (any, error)
}

// Host is the server the extension's tools run on.
type Host interface {
	// CountToolCall records a call of the named tool, as the server's own do.
	CountToolCall(ctx context.Context, name string, workspaceID int64)
	// AsSupervisor is ctx as the account's supervisor agent, from MCP.
	AsSupervisor(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error)
}

// RegisterTaskAgent files the names of the agent behind a change and
// answers it with their ids, as the workspace server's does.
type RegisterTaskAgent func(ctx context.Context, a entity.TaskAgent) entity.TaskAgent

// CallerID is the account a call is made for.
func CallerID(ctx context.Context) int64 {
	return monoflake.IDFromBase62(getUserID(ctx)).Int64()
}

func (s *WorkspaceServer) CountToolCall(ctx context.Context, name string, workspaceID int64) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, name, workspaceID)
}

// AsSupervisor is ctx as a change made over MCP by the account's supervisor
// agent: in the supervisor workspace, as the agent the calling client is,
// when there is one.
func (s *WorkspaceServer) AsSupervisor(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	res, err := s.crud.ListWorkspaces(ctx, entity.ListWorkspacesRequest{UserID: getUserID(ctx)})
	if err != nil {
		return ctx, err
	}
	var sup int64
	for _, w := range res.Workspaces {
		if w.Name == agentlaunch.SupervisorWorkspaceName && w.ForkOfID == 0 {
			sup = w.ID
			break
		}
	}
	if sup == 0 {
		return ctx, nil
	}
	ctx = entity.WithAgentWorkspace(ctx, sup)
	if s.registerAgent == nil {
		return ctx, nil
	}
	agent := entity.TaskAgent{Name: clientName(req)}
	if s.agents != nil {
		if c := s.agents.AgentClient(sup); agent.Name == "" && c != nil {
			agent.Name = c.Name
		}
		if m := s.agents.AgentModels(sup); m != nil {
			agent.Model = m.CurrentModelName()
		}
	}
	if agent.Name == "" {
		return ctx, nil
	}
	return entity.WithTaskAgent(ctx, s.registerAgent(ctx, agent)), nil
}

// clientName is the name the calling client gave itself, if it did.
func clientName(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	p := req.Session.InitializeParams()
	if p == nil || p.ClientInfo == nil {
		return ""
	}
	return p.ClientInfo.Name
}

// registerExtension lists the extension's tools.
func (s *WorkspaceServer) registerExtension() {
	for _, t := range s.extension.Tools {
		mcp.AddTool(s.server, &mcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			Annotations: t.Annotations,
			InputSchema: mcpevent.ActionInputSchema[WorkspaceToolParams](t.Actions),
		}, func(ctx context.Context, req *mcp.CallToolRequest, p WorkspaceToolParams) (*mcp.CallToolResult, any, error) {
			return s.runTool(ctx, req, t.Name, t.Actions, p.Action, p.Payload)
		})
	}
}

// isActionTool is whether name is one of the server's action tools, its own
// or the extension's.
func (s *WorkspaceServer) isActionTool(name string) bool {
	return slices.Contains(actionToolNames, name) || slices.ContainsFunc(s.extension.Tools, func(t Tool) bool { return t.Name == name })
}

// TwoInputs is how every action tool's description tells of its inputs.
const TwoInputs = twoInputs

// TextResponse is a tool's answer of text.
func TextResponse(text string) *mcp.CallToolResult { return textResponse(text) }

// ErrorResponse is a tool's refusal for err, as the server's own tools
// answer it.
func ErrorResponse(err error) *mcp.CallToolResult { return errorResponse(err) }
