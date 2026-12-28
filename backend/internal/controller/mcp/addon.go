// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcphint"
	"github.com/mustafaturan/monoflake"
)

// AddOnCall is the call of an add-on's tool as the server makes it: ctx set
// as the agent calling, and the call the action is given. An error refuses
// the call with its text.
type AddOnCall func(ctx context.Context, req *mcp.CallToolRequest) (context.Context, addon.ToolCall, error)

// AddOnActions are an add-on's tool's actions as a server runs them: each
// counted under the tool's name as the server's own are, then run on what
// call makes of the call. An action's error is the tool's error, its text.
func AddOnActions(t addon.Tool, count func(ctx context.Context, req *mcp.CallToolRequest), call AddOnCall) []ToolAction {
	out := make([]ToolAction, len(t.Actions))
	for i, a := range t.Actions {
		out[i] = NewTypedToolAction(a.Name, a.Summary, a.Payload(), func(ctx context.Context, req *mcp.CallToolRequest, p any) (*mcp.CallToolResult, any, error) {
			count(ctx, req)
			ctx, tc, err := call(ctx, req)
			if err != nil {
				return toolError("%v", err), nil, nil
			}
			text, err := a.Run(ctx, tc, p)
			if err != nil {
				return toolError("%v", err), nil, nil
			}
			return textResult("%s", text), nil, nil
		})
		out[i].Details, out[i].Example, out[i].Reads, out[i].OwnAccountOnly = a.Details, a.Example, a.Reads, a.OwnAccountOnly
	}
	return out
}

// AddOnToolAnnotations are what an add-on's tool says of itself: read-only
// when every action only reads, else whether one may replace or delete.
func AddOnToolAnnotations(t addon.Tool) *mcp.ToolAnnotations {
	switch {
	case !slices.ContainsFunc(t.Actions, func(a addon.ToolAction) bool { return !a.Reads }):
		return mcphint.Read(t.Title)
	case t.Overwrites:
		return mcphint.Overwrite(t.Title)
	}
	return mcphint.Write(t.Title)
}

// AddOnSkillFiles are the add-on tools' references, by their path under the
// built-in skill, and its SKILL.md, given as skill, with a row for each tool
// in its table of tools, before help's, in as many columns. A tool with no
// reference adds nothing.
func AddOnSkillFiles(skill []byte, tools []addon.Tool) map[string][]byte {
	md := string(skill)
	at := strings.Index(md, "| `help` |")
	if at < 0 {
		at = len(md)
	}
	help, _, _ := strings.Cut(md[at:], "\n")
	files := map[string][]byte{}
	var rows strings.Builder
	for _, t := range tools {
		if t.Reference == "" {
			continue
		}
		files["references/"+t.Name+".md"] = []byte(t.Reference)
		rows.WriteString("| `" + t.Name + "` | " + strings.ReplaceAll(t.Summary, "|", "\\|") + " |")
		if strings.Count(help, "|") > 3 {
			rows.WriteString(" [" + t.Name + ".md](references/" + t.Name + ".md) |")
		}
		rows.WriteString("\n")
	}
	if len(files) == 0 {
		return nil
	}
	files["SKILL.md"] = []byte(md[:at] + rows.String() + md[at:])
	return files
}

// Extend adds the add-ons' tools to the server, and their parts of the
// workspace tool's get. It runs before the server is served.
func (ps *WorkspaceServer) Extend(tools []addon.Tool, gets []addon.WorkspaceGet) {
	if len(tools) == 0 && len(gets) == 0 {
		return
	}
	ps.addOnTools, ps.addOnGets = tools, gets
	// Again, for get's summary.
	ps.addWorkspaceTool(ps.mcpServer)
	for _, t := range tools {
		actions := AddOnActions(t, func(ctx context.Context, req *mcp.CallToolRequest) {
			ps.emitTelemetry(ctx, ActionMCPToolCall, t.Name, clientIdentityFromRequest(req))
		}, func(ctx context.Context, req *mcp.CallToolRequest) (context.Context, addon.ToolCall, error) {
			ctx, call := ps.asAgent(ctx, req)
			return ctx, call, nil
		})
		mcp.AddTool(ps.mcpServer, &mcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			Annotations: AddOnToolAnnotations(t),
			InputSchema: ActionInputSchema[WorkspaceParams](actions),
		}, func(ctx context.Context, req *mcp.CallToolRequest, p WorkspaceParams) (*mcp.CallToolResult, any, error) {
			return ps.runTool(ctx, req, t.Name, actions, p.Action, p.Payload)
		})
		ps.addOnActionTools = append(ps.addOnActionTools, ActionTool{Name: t.Name, Summary: t.Summary, Actions: actions})
	}
	// Again, with the tools' references.
	ps.serveBuiltinSkills(ps.mcpServer)
}

// asAgent is ctx as the agent behind the call, from MCP, in this workspace,
// on the task its session works on, and the call an add-on is given.
func (ps *WorkspaceServer) asAgent(ctx context.Context, req *mcp.CallToolRequest) (context.Context, addon.ToolCall) {
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	ctx = entity.WithAgentWorkspace(ctx, ps.workspaceID)
	sessID := ""
	if req != nil && req.Session != nil {
		sessID = req.Session.ID()
	}
	taskID, _ := ps.resolveTaskID(ctx, sessID, "")
	ctx = ps.atWork(ps.withTaskAgent(ctx, req, taskID), req)
	return ctx, addon.ToolCall{UserID: ps.ownerID(), MemberID: monoflake.IDFromBase62(string(auth.MemberOf(ctx))).Int64(), WorkspaceID: ps.workspaceID, ContentID: ps.contentID(), TaskID: taskID, OwnAccount: ps.own}
}

// workspaceGetSummary is what workspace get says it answers, the add-ons'
// parts after its own.
func (ps *WorkspaceServer) workspaceGetSummary() string {
	s := "Get this workspace's title and mission description."
	for _, g := range ps.addOnGets {
		if g.Summary != "" {
			s += " " + g.Summary
		}
	}
	return s
}

// addOnGetText is what the add-ons add to workspace get's answer.
func (ps *WorkspaceServer) addOnGetText(ctx context.Context, req *mcp.CallToolRequest) (string, error) {
	if len(ps.addOnGets) == 0 {
		return "", nil
	}
	var out strings.Builder
	ctx, call := ps.asAgent(ctx, req)
	for _, g := range ps.addOnGets {
		if g.Text == nil {
			continue
		}
		text, err := g.Text(ctx, call)
		if err != nil {
			return "", err
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

// addWorkspaceTool lists the workspace tool.
func (ps *WorkspaceServer) addWorkspaceTool(mcpSrv *mcp.Server) {
	mcp.AddTool(mcpSrv, &mcp.Tool{
		Name:        "workspace",
		Description: WorkspaceToolDescription,
		Annotations: mcphint.Write("This workspace and its events"),
		InputSchema: ActionInputSchema[WorkspaceParams](ps.workspaceActions()),
	}, ps.handleWorkspace)
}

// isActionTool is whether name is one of the server's action tools, its own
// or an add-on's.
func (ps *WorkspaceServer) isActionTool(name string) bool {
	return slices.Contains(actionToolNames, name) || slices.ContainsFunc(ps.addOnActionTools, func(t ActionTool) bool { return t.Name == name })
}

// ToolNameTaken is whether name is one of the server's own tools, or one it
// retired and still answers, which no add-on's tool may have.
func ToolNameTaken(name string) bool {
	_, retired := legacyTools[name]
	return retired || name == "help" || slices.Contains(actionToolNames, name)
}
