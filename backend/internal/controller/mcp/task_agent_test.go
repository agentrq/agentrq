// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// toolCallOn is a tool call arriving on the given session.
func toolCallOn(t *testing.T, ps *WorkspaceServer, sessionID string) *mcp.CallToolRequest {
	t.Helper()
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessionID {
			return &mcp.CallToolRequest{Session: sess}
		}
	}
	t.Fatalf("no connected session has ID %q", sessionID)
	return nil
}

func TestCallingAgent(t *testing.T) {
	t.Run("names a client that is itself the agent", func(t *testing.T) {
		ps, sessionID, _ := connectedIdentityServer(t, "claude-code")
		got := ps.callingAgent(toolCallOn(t, ps, sessionID))
		if got != (entity.TaskAgent{Name: "claude-code"}) {
			t.Errorf("callingAgent() = %+v, want claude-code with no model", got)
		}
	})

	t.Run("names nobody for a call without a session", func(t *testing.T) {
		ps := &WorkspaceServer{}
		if got := ps.callingAgent(nil); got != (entity.TaskAgent{}) {
			t.Errorf("callingAgent(nil) = %+v, want an empty agent", got)
		}
		if got := ps.callingAgent(&mcp.CallToolRequest{}); got != (entity.TaskAgent{}) {
			t.Errorf("callingAgent(no session) = %+v, want an empty agent", got)
		}
	})
}

func TestAgentModelsSnapshotCurrentModelName(t *testing.T) {
	cases := []struct {
		name     string
		snapshot agentlink.ModelsSnapshot
		want     string
	}{
		{"nothing selected", agentlink.ModelsSnapshot{Models: []agentlink.Model{{ID: "a", Name: "A"}}}, ""},
		{"the list's name for it", agentlink.ModelsSnapshot{CurrentModel: "a", Models: []agentlink.Model{{ID: "a", Name: "A"}}}, "A"},
		{"the ID when the list gives no name", agentlink.ModelsSnapshot{CurrentModel: "a", Models: []agentlink.Model{{ID: "a", Name: " "}}}, "a"},
		{"the ID when the list does not have it", agentlink.ModelsSnapshot{CurrentModel: "b", Models: []agentlink.Model{{ID: "a", Name: "A"}}}, "b"},
	}
	for _, c := range cases {
		if got := c.snapshot.CurrentModelName(); got != c.want {
			t.Errorf("%s: CurrentModelName() = %q, want %q", c.name, got, c.want)
		}
	}
}

// A status change registers the calling agent and hands it, with its IDs, to
// the update that records the change.
func TestHandleUpdateTaskStatus_RecordsTheCallingAgent(t *testing.T) {
	updateStatusAs := func(t *testing.T, client string, register RegisterTaskAgentFunc) entity.TaskAgent {
		t.Helper()
		ps, sessionID, _ := connectedIdentityServer(t, client)
		ps.registerTaskAgent = register
		var got entity.TaskAgent
		ps.updateStatus = func(ctx context.Context, taskID int64, status string) (entity.Task, error) {
			got = entity.GetTaskAgent(ctx)
			return entity.Task{ID: taskID, Status: status}, nil
		}
		res, _, err := ps.handleUpdateTaskStatus(context.Background(), toolCallOn(t, ps, sessionID), UpdateTaskStatusParams{
			TaskID: monoflake.ID(42).String(),
			Status: "ongoing",
		})
		if err != nil || res.IsError {
			t.Fatalf("handleUpdateTaskStatus: error %v, result %v; want the status changed", err, res)
		}
		return got
	}

	t.Run("registers the agent and records it", func(t *testing.T) {
		var asked entity.TaskAgent
		got := updateStatusAs(t, "claude-code", func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
			asked = a
			return entity.TaskAgent{Name: a.Name, ID: 7}
		})
		if asked.Name != "claude-code" || got != (entity.TaskAgent{Name: "claude-code", ID: 7}) {
			t.Errorf("registered %+v and recorded %+v, want claude-code registered and recorded with ID 7", asked, got)
		}
	})

	t.Run("records nobody when the server has no registrar", func(t *testing.T) {
		if got := updateStatusAs(t, "claude-code", nil); got != (entity.TaskAgent{}) {
			t.Errorf("recorded %+v, want an empty agent", got)
		}
	})

	// Taking up a task that names no agent names the one that took it, so
	// its follow-ups go back there; any other move names nobody.
	t.Run("names the agent that takes the task up", func(t *testing.T) {
		for status, want := range map[string]string{"ongoing": "claude-code", "completed": ""} {
			ps, sessionID, _ := connectedIdentityServer(t, "claude-code")
			store := &fakeSessions{}
			ps.SetAgentSessions(store)
			ps.updateStatus = func(_ context.Context, taskID int64, s string) (entity.Task, error) {
				return entity.Task{ID: taskID, Status: s}, nil
			}
			if _, _, err := ps.handleUpdateTaskStatus(context.Background(), toolCallOn(t, ps, sessionID), UpdateTaskStatusParams{
				TaskID: monoflake.ID(42).String(), Status: status,
			}); err != nil {
				t.Fatal(err)
			}
			if got := store.named[42]; got != want {
				t.Errorf("%s: named %q, want %q", status, got, want)
			}
		}
	})

	// A session that reported who it is is named by the id it was started
	// as, which a launch can start again, not by the name it gave.
	t.Run("names a reporting session by the id it was started as", func(t *testing.T) {
		ps, sessionID, _ := connectedIdentityServer(t, "acp-bridge")
		store := &fakeSessions{}
		ps.SetAgentSessions(store)
		ps.HandleAgentIdentity(context.Background(), sessionID, agentlink.IdentityReport{Agent: "claude-acp", Name: "claude"})
		ps.updateStatus = func(_ context.Context, taskID int64, s string) (entity.Task, error) {
			return entity.Task{ID: taskID, Status: s}, nil
		}
		if _, _, err := ps.handleUpdateTaskStatus(context.Background(), toolCallOn(t, ps, sessionID), UpdateTaskStatusParams{
			TaskID: monoflake.ID(42).String(), Status: "ongoing",
		}); err != nil {
			t.Fatal(err)
		}
		if got := store.named[42]; got != "claude-acp" {
			t.Errorf("named %q, want claude-acp", got)
		}
		if ps.callerInfo(nil) != nil || launchName(nil) != "" {
			t.Error("no call named an agent")
		}
	})
}

// A reply is put down to the agent that wrote it, with the model and
// reasoning level its session last reported.
func TestHandleReply_RecordsTheWritingAgent(t *testing.T) {
	ps, sessionID, _ := connectedIdentityServer(t, "acp-bridge")
	ps.HandleAgentIdentity(context.Background(), sessionID, agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	ps.agentModels = map[string]agentlink.ModelsSnapshot{sessionID: {CurrentModel: "gpt-5", Models: []agentlink.Model{{ID: "gpt-5", Name: "GPT-5"}}}}
	ps.agentEffort = map[string]agentlink.EffortSnapshot{sessionID: {CurrentEffort: "high", Efforts: []agentlink.Effort{{ID: "high", Name: "High"}}}}
	var asked, got entity.TaskAgent
	ps.registerTaskAgent = func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
		asked = a
		a.ID, a.ModelID, a.EffortID = 7, 8, 9
		return a
	}
	ps.reply = func(ctx context.Context, _, _ string, _ []entity.Attachment, _ any) (int64, error) {
		got = entity.GetTaskAgent(ctx)
		return 1, nil
	}

	res, _, err := ps.handleReply(context.Background(), toolCallOn(t, ps, sessionID), ReplyParams{TaskID: monoflake.ID(42).String(), Text: "done"})
	if err != nil || res.IsError {
		t.Fatalf("handleReply: error %v, result %v; want the reply sent", err, res)
	}
	if want := (entity.TaskAgent{Name: "codex", Model: "GPT-5", Effort: "High"}); asked != want {
		t.Errorf("registered %+v, want %+v", asked, want)
	}
	if got.ID != 7 || got.ModelID != 8 || got.EffortID != 9 {
		t.Errorf("the reply was written as %+v, want the registered IDs", got)
	}
}

// toolCallFrom is a tool call arriving on the session of the client that
// gave this name: in-memory sessions share one empty ID.
func toolCallFrom(t *testing.T, ps *WorkspaceServer, clientName string) *mcp.CallToolRequest {
	t.Helper()
	for sess := range ps.mcpServer.Sessions() {
		if p := sess.InitializeParams(); p != nil && p.ClientInfo != nil && p.ClientInfo.Name == clientName {
			return &mcp.CallToolRequest{Session: sess}
		}
	}
	t.Fatalf("no connected session is %q", clientName)
	return nil
}

// agentrq-ws is a tool an agent runs to act for itself, never an agent: a
// reply or status change it sends on a task is the task's agent's.
func TestWithTaskAgent_CLICallIsTheTasksAgents(t *testing.T) {
	// A workspace running codex, then claude-code, and the CLI, with a task
	// that names taskAgent.
	setup := func(t *testing.T, taskAgent string) (*WorkspaceServer, *mcp.CallToolRequest) {
		t.Helper()
		ps, _, _ := connectedIdentityServer(t, "codex")
		streamFor(ps, connectSession(t, ps, "claude-code"))
		streamFor(ps, connectSession(t, ps, "agentrq-ws"))
		store := &fakeSessions{}
		ps.SetAgentSessions(store)
		ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
			if id != 42 {
				return entity.Task{}, errors.New("no such task")
			}
			return entity.Task{ID: 42, ChosenAgentID: store.AgentID(taskAgent), ChosenModelID: 5, ChosenEffortID: 6}, nil
		}
		ps.registerTaskAgent = func(_ context.Context, a entity.TaskAgent) entity.TaskAgent {
			return entity.TaskAgent{Name: a.Name, ID: store.AgentID(a.Name)}
		}
		return ps, toolCallFrom(t, ps, "agentrq-ws")
	}
	ids := fakeSessions{}

	t.Run("credits the task's agent while it is attached, not the workspace's first", func(t *testing.T) {
		ps, req := setup(t, "claude-code")
		got := entity.GetTaskAgent(ps.withTaskAgent(context.Background(), req, 42))
		if got != (entity.TaskAgent{Name: "claude-code", ID: ids.AgentID("claude-code")}) {
			t.Errorf("recorded %+v, want claude-code", got)
		}
	})

	t.Run("credits the task's own record of its agent when that agent is not attached", func(t *testing.T) {
		ps, req := setup(t, "gemini")
		got := entity.GetTaskAgent(ps.withTaskAgent(context.Background(), req, 42))
		if got != (entity.TaskAgent{ID: ids.AgentID("gemini"), ModelID: 5, EffortID: 6}) {
			t.Errorf("recorded %+v, want the task's gemini, model 5, level 6", got)
		}
	})

	t.Run("credits nobody when the task names no agent or cannot be read", func(t *testing.T) {
		ps, req := setup(t, "")
		for _, id := range []int64{42, 7} {
			if got := entity.GetTaskAgent(ps.withTaskAgent(context.Background(), req, id)); got != (entity.TaskAgent{}) {
				t.Errorf("task %d: recorded %+v, want nobody", id, got)
			}
		}
		ps.getTask = nil
		if got := entity.GetTaskAgent(ps.withTaskAgent(context.Background(), req, 42)); got != (entity.TaskAgent{}) {
			t.Errorf("no task reader: recorded %+v, want nobody", got)
		}
	})

	t.Run("credits the task's own record when nothing registers names", func(t *testing.T) {
		ps, req := setup(t, "claude-code")
		ps.registerTaskAgent = nil
		got := entity.GetTaskAgent(ps.withTaskAgent(context.Background(), req, 42))
		if got != (entity.TaskAgent{ID: ids.AgentID("claude-code"), ModelID: 5, EffortID: 6}) {
			t.Errorf("recorded %+v, want the task's own record", got)
		}
	})

	t.Run("never names the task, or the workspace, after the CLI", func(t *testing.T) {
		ps, req := setup(t, "")
		if got := ps.callerInfo(req); got != nil {
			t.Errorf("callerInfo(cli) = %+v, want nil", got)
		}
		for _, name := range cliClientNames {
			replies := 0
			alone := permissionServer(t, &replies)
			streamFor(alone, connectedServer(t, alone, name))
			if got := alone.AgentClient(); got != nil {
				t.Errorf("AgentClient() = %+v, want nil: %s is no agent", got, name)
			}
		}
	})
}

// Both command-line clients are the CLI, and nothing else is, not even a
// name that only contains one of theirs.
func TestIsCLI(t *testing.T) {
	for name, want := range map[string]bool{
		"agentrq-workspace":    true,
		"agentrq-ws":           true,
		"claude-code":          false,
		"agentrq-workspace-v2": false,
		"":                     false,
	} {
		if got := isCLI(&agentlink.ClientInfo{Name: name}); got != want {
			t.Errorf("isCLI(%q) = %v, want %v", name, got, want)
		}
	}
	if isCLI(nil) {
		t.Error("isCLI(nil) = true, want false")
	}
}
