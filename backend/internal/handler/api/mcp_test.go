// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The doubles the handler tests inject through the mcpManager seam.
//
// Both are deliberately dumb: they record what they were asked and answer with
// whatever the test set. Nothing here simulates a gateway — the point of the
// seam is that a handler test does not have to.

// fakeMCPManager hands back one server for every workspace.
//
// `server` left as the zero value is a genuinely nil interface, which is what
// "no server for this workspace" has to look like for the handler's nil checks
// to mean anything. Note the field is the interface rather than a concrete
// pointer: a test that stored a nil *fakeWorkspaceServer here would hand back a
// non-nil interface wrapping a nil pointer, which is the exact trap
// liveMCPManager.Get exists to avoid.
type fakeMCPManager struct {
	server workspaceServer

	models      *agentlink.ModelsSnapshot
	effort      *agentlink.EffortSnapshot
	commands    *agentlink.CommandsSnapshot
	draft       *agentlink.DraftSnapshot
	client      *agentlink.ClientInfo
	agents      []agentlink.AgentState
	connected   bool
	supportStop bool
	endsTurns   bool

	removed []int64
	deleted []int64
}

func (f *fakeMCPManager) Get(workspaceID int64, userID string) workspaceServer { return f.server }
func (f *fakeMCPManager) Remove(workspaceID int64)                             { f.removed = append(f.removed, workspaceID) }
func (f *fakeMCPManager) Delete(workspaceID int64)                             { f.deleted = append(f.deleted, workspaceID) }
func (f *fakeMCPManager) IsAgentConnected(workspaceID int64) bool              { return f.connected }
func (f *fakeMCPManager) SupportsStop(workspaceID int64) bool                  { return f.supportStop }
func (f *fakeMCPManager) EndsTurns(workspaceID int64) bool                     { return f.endsTurns }
func (f *fakeMCPManager) IsAgentConnectedAs(_ int64, agent string) bool {
	return slices.ContainsFunc(f.agents, func(a agentlink.AgentState) bool { return a.Agent == agent })
}

func (f *fakeMCPManager) AgentModels(workspaceID int64) *agentlink.ModelsSnapshot {
	return f.models
}

func (f *fakeMCPManager) AgentEffort(workspaceID int64) *agentlink.EffortSnapshot {
	return f.effort
}

func (f *fakeMCPManager) AgentCommands(workspaceID int64) *agentlink.CommandsSnapshot {
	return f.commands
}

func (f *fakeMCPManager) AgentDraft(workspaceID, taskID int64) *agentlink.DraftSnapshot {
	return f.draft
}

func (f *fakeMCPManager) AgentClient(workspaceID int64) *agentlink.ClientInfo { return f.client }

func (f *fakeMCPManager) Agents(workspaceID int64) []agentlink.AgentState { return f.agents }

// fakeWorkspaceServer records what the handler asked a connected agent to do.
//
// The zero value answers every request the way a server with nothing connected
// does: no error from the notifications, and a StopOutcome that did nothing —
// which `Acted()` reads as false.
type fakeWorkspaceServer struct {
	verdict          entity.PermissionVerdict
	autoAllowedCalls int
	sendings         []int64
	held             []string

	modelID    string
	modelCalls int
	modelErr   error

	effort      string
	effortCalls int
	effortErr   error
	mode        string
	modeCalls   int
	modeErr     error

	stopOutcome mcpctrl.StopOutcome
	// cancelled records each task SendCancelNotification was asked to stop.
	cancelled []int64
	// stopped is those of them that were the person's own Stop.
	stopped    []int64
	turnsEnded []int64

	// elicitErr is RespondToElicitation's answer: nobody waiting, when set.
	elicitErr error
	// elicitHeld: the question's turn is on its way to another connection.
	elicitHeld    bool
	elicitNotHeld error
	// elicitAction and elicitContent are the answer it was given.
	elicitAction  string
	elicitContent map[string]any

	// calls records, in order, which of PrepareTerminalForTask/
	// SendChannelNotification the handler made — a test asserting a push order
	// needs to see the sequence, not just a count of each.
	calls               []string
	clearedTaskID       int64
	clearContextWanted  bool
	notifiedTaskID      int64
	notifiedContent     string
	notifiedAttachments []entity.Attachment
	notifiedMessages    []int64
	notifiedOffer       bool

	// notes are the workspace's notes AgentTaskBody appends; handedOver
	// records each task it was asked for, with the note id it was given.
	notes      string
	handedOver [][2]int64

	// archivedAt is the last UpdateArchivedAt value; archivedAtCalls counts them.
	archivedAt      *time.Time
	archivedAtCalls int
	// switchAgent is the agent the last model or effort switch named.
	switchAgent string
	// room is what HasRoomFor answers; roomAsked, the task it was asked for.
	room      bool
	roomAsked []int64
	// forkRoomAsked lists the tasks HasRoomForFork was asked about.
	forkRoomAsked []int64
	// released lists the tasks ReleaseTask was asked to forget.
	released []int64
	// runs has a native agent on every task; closed lists the turns closed.
	runs   bool
	closed []agentlink.CutTurn
}

func (f *fakeWorkspaceServer) HasRoomFor(ctx context.Context, taskID int64) bool {
	f.roomAsked = append(f.roomAsked, taskID)
	return f.room
}

func (f *fakeWorkspaceServer) HasRoomForFork(ctx context.Context, sourceID int64) bool {
	f.forkRoomAsked = append(f.forkRoomAsked, sourceID)
	return f.room
}

func (f *fakeWorkspaceServer) ReleaseTask(ctx context.Context, taskID int64) {
	f.released = append(f.released, taskID)
}

func (f *fakeWorkspaceServer) RunsTask(int64) bool { return f.runs }

func (f *fakeWorkspaceServer) CloseCutTurn(_ context.Context, t agentlink.CutTurn, _ bool) {
	f.closed = append(f.closed, t)
}

func (f *fakeWorkspaceServer) SetAgentModel(ctx context.Context, agent, modelID string) error {
	f.modelCalls++
	f.modelID, f.switchAgent = modelID, agent
	return f.modelErr
}

func (f *fakeWorkspaceServer) SetAgentEffort(ctx context.Context, agent, effort string) error {
	f.effortCalls++
	f.effort, f.switchAgent = effort, agent
	return f.effortErr
}

func (f *fakeWorkspaceServer) SetAgentMode(ctx context.Context, agent, modeID string) error {
	f.modeCalls++
	f.mode, f.switchAgent = modeID, agent
	return f.modeErr
}

func (f *fakeWorkspaceServer) SendCancelNotification(ctx context.Context, taskID int64) mcpctrl.StopOutcome {
	f.cancelled = append(f.cancelled, taskID)
	return f.stopOutcome
}

func (f *fakeWorkspaceServer) StopTask(ctx context.Context, taskID int64) mcpctrl.StopOutcome {
	f.stopped = append(f.stopped, taskID)
	return f.SendCancelNotification(ctx, taskID)
}

func (f *fakeWorkspaceServer) EndTurn(ctx context.Context, taskID int64) mcpctrl.StopOutcome {
	f.turnsEnded = append(f.turnsEnded, taskID)
	return f.stopOutcome
}

// sendings is what is off the hand-over now, and held what was given after a
// Stop had held it.
func (f *fakeWorkspaceServer) Sending(messageID int64) func() {
	f.sendings = append(f.sendings, messageID)
	return func() { f.sendings = f.sendings[:len(f.sendings)-1] }
}

func (f *fakeWorkspaceServer) SendHeld(_ context.Context, taskID int64, m entity.Message, reopened bool) {
	f.held = append(f.held, fmt.Sprintf("task %d message %d reopened=%v, off the hand-over %v", taskID, m.ID, reopened, f.sendings))
}

// The rest of the interface, which these tests do not exercise. Present because
// the handler needs them, not because anything here asserts on them.

func (f *fakeWorkspaceServer) SendChannelNotification(ctx context.Context, taskID int64, content string, attachments ...entity.Attachment) {
	f.calls = append(f.calls, "SendChannelNotification")
	f.notifiedTaskID = taskID
	f.notifiedContent = content
	f.notifiedAttachments = attachments
	f.notifiedMessages = agentlink.MessagesOf(ctx)
	_, f.notifiedOffer = agentlink.TaskOfferOf(ctx)
}

func (f *fakeWorkspaceServer) AgentTaskBody(ctx context.Context, taskID, agentNoteID int64, body string) string {
	f.handedOver = append(f.handedOver, [2]int64{taskID, agentNoteID})
	if f.notes == "" {
		return body
	}
	return body + "\n\n" + f.notes
}

func (f *fakeWorkspaceServer) PrepareTerminalForTask(ctx context.Context, taskID int64, clearContext bool) {
	f.calls = append(f.calls, "PrepareTerminalForTask")
	f.clearedTaskID = taskID
	f.clearContextWanted = clearContext
}

func (f *fakeWorkspaceServer) SendPermissionVerdict(_ context.Context, v entity.PermissionVerdict) error {
	f.verdict = v
	return nil
}

func (f *fakeWorkspaceServer) RespondToElicitation(requestID, action string, content map[string]any) error {
	f.elicitAction, f.elicitContent = action, content
	return f.elicitErr
}

func (f *fakeWorkspaceServer) HoldElicitationAnswer(context.Context, int64, string, string, map[string]any) (bool, error) {
	return f.elicitHeld, f.elicitNotHeld
}

func (f *fakeWorkspaceServer) UpdateArchivedAt(at *time.Time) {
	f.archivedAtCalls++
	f.archivedAt = at
}

func (f *fakeWorkspaceServer) UpdateMetadata(name, description, icon string) {}
func (f *fakeWorkspaceServer) UpdateAutoAllowedTools(tools []string)         { f.autoAllowedCalls++ }

// The adapter's one job, and the reason it is written out rather than promoted.
//
// A manager that builds no server returns a nil *WorkspaceServer. Returned
// straight through, that becomes an interface holding a typed nil — not nil
// itself — and the seven `srv == nil` / `srv != nil` guards in this package all
// silently invert. What follows is a method call on a nil pointer that panics
// on its first field access, so the failure would surface far from its cause.
func TestLiveMCPManagerGet(t *testing.T) {
	t.Run("no server is a nil interface, not a typed nil", func(t *testing.T) {
		m := liveMCPManager{mcpctrl.NewManager(
			func(workspaceID int64, userID string) *mcpctrl.WorkspaceServer { return nil },
		)}

		got := m.Get(1, "user")
		if got != nil {
			t.Fatalf("Get() = %#v, want an interface that compares equal to nil", got)
		}
	})

	t.Run("a real server is handed back", func(t *testing.T) {
		srv := &mcpctrl.WorkspaceServer{}
		m := liveMCPManager{mcpctrl.NewManager(
			func(workspaceID int64, userID string) *mcpctrl.WorkspaceServer { return srv },
		)}

		got := m.Get(1, "user")
		if got == nil {
			t.Fatal("Get() = nil, want the server the manager built")
		}
		if got != workspaceServer(srv) {
			t.Errorf("Get() returned some other server: %#v", got)
		}
	})
}
