// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/addon"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcpskill"
)

// AddOns are what the add-ons that are on add to the server. Their zero
// value adds nothing.
type AddOns struct {
	// Tools are the add-ons' supervisor tools, after the server's own.
	Tools []addon.Tool
	// Instructions are lines of the instructions' list of tools.
	Instructions []string
	// TriggerKinds are the add-ons' trigger targets: with any, a trigger
	// may name one in place of a workspace.
	TriggerKinds []string
	// RegisterTaskAgent files the supervisor's agent, named in what the
	// add-ons' tools write; nil names none.
	RegisterTaskAgent func(ctx context.Context, a entity.TaskAgent) entity.TaskAgent
}

// registerAddOns lists the add-ons' tools.
func (s *WorkspaceServer) registerAddOns() {
	for _, t := range s.addOns.Tools {
		actions := mcpevent.AddOnActions(t, func(ctx context.Context, _ *mcp.CallToolRequest) {
			s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, t.Name, 0)
		}, s.asSupervisor)
		mcp.AddTool(s.server, &mcp.Tool{
			Name:        t.Name,
			Description: t.Description,
			Annotations: mcpevent.AddOnToolAnnotations(t),
			InputSchema: mcpevent.ActionInputSchema[WorkspaceToolParams](actions),
		}, func(ctx context.Context, req *mcp.CallToolRequest, p WorkspaceToolParams) (*mcp.CallToolResult, any, error) {
			return s.runTool(ctx, req, t.Name, actions, p.Action, p.Payload)
		})
		s.addOnTools = append(s.addOnTools, mcpevent.ActionTool{Name: t.Name, Summary: t.Summary, Actions: actions})
	}
}

// supervisor is the workspace whose agent calls: the supervisor or the fork of
// it the token names, else, for a token that names only the account, the
// account's supervisor workspace. The zero workspace is an account with none.
func (s *WorkspaceServer) supervisor(ctx context.Context, userID string, archived bool) (entity.Workspace, error) {
	if id := entity.GetCallingSupervisor(ctx); id != 0 {
		res, err := s.crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: id, UserID: userID})
		if err != nil {
			return entity.Workspace{}, err
		}
		return res.Workspace, nil
	}
	res, err := s.crud.ListWorkspaces(ctx, entity.ListWorkspacesRequest{UserID: userID, IncludeArchived: archived})
	if err != nil {
		return entity.Workspace{}, err
	}
	if i := slices.IndexFunc(res.Workspaces, entity.Workspace.IsSupervisor); i >= 0 {
		return res.Workspaces[i], nil
	}
	return entity.Workspace{}, nil
}

// asSupervisor is ctx as a change made over MCP by the account's supervisor
// agent, in the workspace it calls from, as the agent the calling client is,
// and the call an add-on's tool is given: its workspace is the supervisor's
// or its fork's, 0 when the account has none.
func (s *WorkspaceServer) asSupervisor(ctx context.Context, req *mcp.CallToolRequest) (context.Context, addon.ToolCall, error) {
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	userID := getUserID(ctx)
	call := addon.ToolCall{UserID: parseID(userID), MemberID: parseID(string(auth.MemberOf(ctx))), OwnAccount: s.own}
	w, err := s.supervisor(ctx, userID, false)
	if err != nil || w.ID == 0 {
		return ctx, call, err
	}
	call.WorkspaceID, call.ContentID = w.ID, cmp.Or(w.ForkOfID, w.ID)
	ctx = entity.WithAgentWorkspace(ctx, call.WorkspaceID)
	// The calling client's name, else the agent connected to that workspace.
	agent := entity.TaskAgent{Name: clientName(req)}
	if s.agents != nil {
		if c := s.agents.AgentClient(call.WorkspaceID); agent.Name == "" && c != nil {
			agent.Name = c.Name
		}
		if m := s.agents.AgentModels(call.WorkspaceID); m != nil {
			agent.Model = m.CurrentModelName()
		}
	}
	if agent.Name == "" || s.addOns.RegisterTaskAgent == nil {
		return ctx, call, nil
	}
	return entity.WithTaskAgent(ctx, s.addOns.RegisterTaskAgent(ctx, agent)), call, nil
}

// own is nil when the agent calling has the rights of the account's own person.
func (s *WorkspaceServer) own(ctx context.Context) error {
	return s.rights.Own(ctx, parseID(getUserID(ctx)))
}

// ownAccountOnly is a, refused to an agent with a member's rights.
func ownAccountOnly(a mcpevent.ToolAction) mcpevent.ToolAction {
	a.OwnAccountOnly = true
	return a
}

// cliClientName is what agentrq-core, the account's command-line client,
// calls itself. The supervisor's agent runs it to act for itself, so it is
// never an agent, and what it does is the connected agent's.
const cliClientName = "agentrq-core"

// clientName is the name the calling client gave itself, if it did and is
// not agentrq-core.
func clientName(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	p := req.Session.InitializeParams()
	if p == nil || p.ClientInfo == nil || p.ClientInfo.Name == cliClientName {
		return ""
	}
	return p.ClientInfo.Name
}

// isActionTool is whether name is one of the server's action tools, its own
// or an add-on's.
func (s *WorkspaceServer) isActionTool(name string) bool {
	return slices.Contains(actionToolNames, name) || slices.ContainsFunc(s.addOnTools, func(t mcpevent.ActionTool) bool { return t.Name == name })
}

// instructions are the server's instructions, the add-ons' lines in its
// list of tools.
func instructions(a AddOns) string {
	var lines strings.Builder
	for _, l := range a.Instructions {
		lines.WriteString(l + "\n")
	}
	return strings.Replace(serverInstructions, addOnInstructionsAt, lines.String()+addOnInstructionsAt, 1)
}

// addOnInstructionsAt is the line of serverInstructions the add-ons' lines
// go before: the end of its list of tools.
const addOnInstructionsAt = "IDs come from list and get results"

// setupToolsFor are the tools the setup page lists: the server's own, the
// add-ons', then help.
func setupToolsFor(a AddOns) []toolSummary {
	tools := slices.Clone(setupTools[:len(setupTools)-1])
	for _, t := range a.Tools {
		tools = append(tools, toolSummary{t.Name, t.Setup})
	}
	return append(tools, setupTools[len(setupTools)-1])
}

// skillsFor are the built-in skills with the add-on tools' references.
func skillsFor(tools []addon.Tool) *mcpskill.Set {
	files := mcpevent.AddOnSkillFiles(builtinSkills.Files()["skill://agentrq/SKILL.md"], tools)
	if files == nil {
		return builtinSkills
	}
	return builtinSkills.With("agentrq", files)
}

// triggerAction is a trigger's action as the server offers it: withTarget,
// taking targetKind and targetId, when an add-on has a target, so a server
// without one never offers them.
func (s *WorkspaceServer) triggerAction(workspace, withTarget mcpevent.ToolAction) mcpevent.ToolAction {
	if len(s.addOns.TriggerKinds) == 0 {
		return workspace
	}
	return withTarget
}

// targetsDetails is what a trigger's help says of the add-ons' targets.
func (s *WorkspaceServer) targetsDetails() string {
	if len(s.addOns.TriggerKinds) == 0 {
		return ""
	}
	return " A trigger may name targetKind, one of " + strings.Join(s.addOns.TriggerKinds, ", ") + ", and targetId in place of workspaceId: the add-on whose target it is makes its work when the event fires. Such a trigger takes no assignee, cronSchedule, allowAllCommands or emitEventId."
}

// ToolNameTaken is whether name is one of the server's own tools, or one it
// retired and still answers, which no add-on's tool may have.
func ToolNameTaken(name string) bool {
	_, retired := legacyTools[name]
	return retired || name == "help" || slices.Contains(actionToolNames, name)
}
