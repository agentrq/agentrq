// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The handler's view of the MCP controller, narrowed to what it actually uses.
//
// Declared here, in the package that consumes them, rather than beside the
// implementations: these are the handler's requirements, and a workspace server
// should not have to know that an HTTP layer exists in order to describe
// itself. It also means adding a method to the controller does not widen this
// surface by accident — the interface only grows when a handler reaches for
// something new.
//
// The reason they exist at all is testability. Both are satisfied in production
// by exactly one type, and neither is a plugin point: what they buy is a
// handler test that can drive a *successful* call. Before this, `Get` handed
// back a concrete `*mcpctrl.WorkspaceServer` whose fields are unexported, and
// the only way to obtain one that would accept a model or a reasoning-level change
// was to stand up a live MCP session — which needs unexported test helpers from
// the controller's own package. So every handler test could reach the refusals
// and none could reach the success, and the two routes that ask an agent to do
// something sat at 71.4% and 88.5% with their happy paths untested.

type (
	// mcpManager is the part of mcpctrl.Manager this package uses.
	mcpManager interface {
		// Get returns the workspace's server, or nil if there is none.
		//
		// Callers test the result against nil and several act on it without
		// testing at all, so an implementation must return a genuinely nil
		// interface rather than a nil pointer inside one. See liveMCPManager.Get.
		Get(workspaceID int64, userID string) workspaceServer
		Remove(workspaceID int64)
		// Delete is Remove for a workspace that was deleted: what waits on it
		// is refused.
		Delete(workspaceID int64)
		IsAgentConnected(workspaceID int64) bool
		IsAgentConnectedAs(workspaceID int64, agent string) bool
		SupportsStop(workspaceID int64) bool
		EndsTurns(workspaceID int64) bool
		AgentModels(workspaceID int64) *agentlink.ModelsSnapshot
		AgentEffort(workspaceID int64) *agentlink.EffortSnapshot
		AgentCommands(workspaceID int64) *agentlink.CommandsSnapshot
		AgentDraft(workspaceID, taskID int64) *agentlink.DraftSnapshot
		AgentClient(workspaceID int64) *agentlink.ClientInfo
		Agents(workspaceID int64) []agentlink.AgentState
	}

	// workspaceServer is the part of one workspace's MCP server this package
	// uses: everything the HTTP layer asks a connected agent to do, plus the
	// workspace metadata a running server has to be told about.
	workspaceServer interface {
		SetAgentModel(ctx context.Context, agent, modelID string) error
		SetAgentEffort(ctx context.Context, agent, effort string) error
		SetAgentMode(ctx context.Context, agent, modeID string) error
		SendChannelNotification(ctx context.Context, taskID int64, content string, attachments ...entity.Attachment)
		// HandOverSoon gives the agent what waits for it.
		HandOverSoon()
		// HasRoomFor reports whether the agent the task would go to is
		// free, while another task is ongoing.
		HasRoomFor(ctx context.Context, taskID int64) bool
		// HasRoomForFork is HasRoomFor for a fork of the task, before the
		// fork exists: it goes to the task's agent.
		HasRoomForFork(ctx context.Context, sourceID int64) bool
		// Brief is what was written with a task, to go before its body, with
		// those messages' files. The push that holds it goes under briefed.
		Brief(ctx context.Context, t entity.Task) (briefed context.Context, block string, files []entity.Attachment)
		// AgentTaskBody is a task's body with the workspace's notes, which
		// go with the task only when it is handed to the agent, and records
		// which notes those were.
		AgentTaskBody(ctx context.Context, taskID, agentNoteID int64, body string) string
		// PrepareTerminalForTask clears at most once per handover, however many
		// times the task is then pushed — so a caller pushes freely and never
		// has to decide whether this one is a repeat.
		PrepareTerminalForTask(ctx context.Context, taskID int64, clearContext bool)
		SendPermissionVerdict(ctx context.Context, v entity.PermissionVerdict) error
		// SendCancelNotification stops the task's turn. StopTask is the person's
		// own Stop: what waits for the agent is kept as not delivered. EndTurn
		// is their Send now: what waits goes next.
		SendCancelNotification(ctx context.Context, taskID int64) mcpctrl.StopOutcome
		StopTask(ctx context.Context, taskID int64) mcpctrl.StopOutcome
		EndTurn(ctx context.Context, taskID int64) mcpctrl.StopOutcome
		// ReleaseTask has the native agents forget their session for a task
		// handed to another agent.
		ReleaseTask(ctx context.Context, taskID int64)
		// RunsTask reports whether a native agent connected here is in a turn
		// of the task.
		RunsTask(taskID int64) bool
		// CloseCutTurn closes the cards, and with ended the footer, of a turn
		// no agent will take up again.
		CloseCutTurn(ctx context.Context, t agentlink.CutTurn, ended bool)
		RespondToElicitation(ctx context.Context, requestID, action string, content map[string]any) error
		HoldElicitationAnswer(ctx context.Context, taskID int64, requestID, action string, content map[string]any) (bool, error)
		UpdateArchivedAt(at *time.Time)
		UpdateMetadata(name, description, icon string)
		UpdateAutoAllowedTools(tools []string)
	}
)

// liveMCPManager is the real manager, seen through the interface above.
//
// The wrapper exists for one narrow reason: Go has no covariant return types.
// *mcpctrl.Manager already has every method mcpManager names, but its Get
// returns *mcpctrl.WorkspaceServer where the interface says workspaceServer —
// and that alone means it does not satisfy it, however compatible the two are.
// Everything other than Get is promoted from the embedded manager unchanged.
type liveMCPManager struct {
	*mcpctrl.Manager
}

// Get returns the workspace's server, and turns "no server" into a nil
// interface.
//
// This conversion is the whole reason the method is written out rather than
// promoted, and removing it would be silent. `return l.Manager.Get(...)` would
// wrap a nil *WorkspaceServer in a non-nil interface value, because an
// interface holding a typed nil is not nil. Seven call sites across this
// package guard their work with `srv != nil` or `srv == nil`; every one of them
// would quietly invert, and the first method called on the nil pointer behind
// the interface panics on its first field access.
//
// In production the manager builds a server on demand and this is never nil.
// The path exists because a caller may hold a manager that cannot build one,
// which is precisely the state the handler's 404 answers describe.
func (l liveMCPManager) Get(workspaceID int64, userID string) workspaceServer {
	srv := l.Manager.Get(workspaceID, userID)
	if srv == nil {
		return nil
	}
	return srv
}
