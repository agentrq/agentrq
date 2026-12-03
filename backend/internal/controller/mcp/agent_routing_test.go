// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
)

// namingTasks has ps read each task as naming the agent agentOf gives it, by
// the id the store files that name under.
func namingTasks(ps *WorkspaceServer, store *fakeSessions, agentOf map[int64]string) {
	ps.SetAgentSessions(store)
	ps.getTask = func(_ context.Context, id int64) (model.Task, error) {
		return model.Task{ID: id, Status: "notstarted", AgentID: store.AgentID(agentOf[id])}, nil
	}
}

// codexAndGemini attaches two idle links, Codex then Gemini, each named.
func codexAndGemini(ps *WorkspaceServer) (codex, gemini *fakeLink) {
	codex, gemini = &fakeLink{id: "acp1:a", free: 1}, &fakeLink{id: "acp1:b", free: 1}
	ps.AttachAgentLink(codex)
	ps.AttachAgentLink(gemini)
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	return codex, gemini
}

// A task that names its agent goes to that agent alone, named by the id it
// was started as or the name it gave; one naming none goes to the first free
// link, as before; one naming an agent that is not here goes nowhere.
func TestAPushGoesToTheTasksAgent(t *testing.T) {
	ps, _ := newLinkServer(t)
	namingTasks(ps, &fakeSessions{}, map[int64]string{1: "gemini-cli", 2: "codex-acp", 4: "claude-acp"})
	codex, gemini := codexAndGemini(ps)
	ctx := context.Background()

	for id := int64(1); id <= 4; id++ {
		ps.SendChannelNotification(ctx, id, "task")
	}
	codexGot, _, _ := codex.recorded()
	geminiGot, _, _ := gemini.recorded()
	if want := []string{fmtTask(2, "task"), fmtTask(3, "task")}; len(codexGot) != 2 || codexGot[0] != want[0] || codexGot[1] != want[1] {
		t.Errorf("codex got %v, want tasks 2 and 3", codexGot)
	}
	if len(geminiGot) != 1 || geminiGot[0] != fmtTask(1, "task") {
		t.Errorf("gemini got %v, want task 1 alone", geminiGot)
	}
}

// An MCP client is a task's agent by the name it connected with: it hears a
// task naming it, and not one naming another agent.
func TestAPushReachesOnlyTheMCPClientsRunningTheTasksAgent(t *testing.T) {
	ps := pushServer(t)
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	// Reached once per session notified: once, for the Claude Code task.
	tokens.EXPECT().ValidateToken("a-session-id-longer-than-twelve").Return(nil, errNotTheRealThing).Times(1)
	ps.tokenSvc = tokens
	namingTasks(ps, &fakeSessions{}, map[int64]string{1: "claude-code", 2: "codex-acp"})
	namedSession(t, ps, "a-session-id-longer-than-twelve") // Claude Code

	ps.SendChannelNotification(context.Background(), 1, "for Claude Code")
	ps.SendChannelNotification(context.Background(), 2, "for Codex")
}

// The queue passes over a task whose agent is not here, rather than hand it
// to another, and offers the next one; a task naming none is anyone's.
func TestPollOncePassesOverATaskWhoseAgentIsNotHere(t *testing.T) {
	ps := pushServer(t)
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	ps.AttachAgentLink(&fakeLink{id: "acp1:a", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})

	waiting := model.Task{ID: 7, Status: "notstarted", Assignee: "agent", AgentID: store.AgentID("gemini")}
	mine := model.Task{ID: 8, Status: "notstarted", Assignee: "agent", AgentID: store.AgentID("codex")}
	if got := ps.pollOnce(pendingTaskRepo(waiting, mine)); got != 8 {
		t.Errorf("offered %d, want 8: Gemini's task waits for Gemini", got)
	}
	if got := ps.pollOnce(pendingTaskRepo(waiting)); got != 0 {
		t.Errorf("offered %d, want nothing while only Gemini's task waits", got)
	}
	anyone := model.Task{ID: 9, Status: "notstarted", Assignee: "agent"}
	if got := ps.pollOnce(pendingTaskRepo(waiting, anyone)); got != 9 {
		t.Errorf("offered %d, want 9: a task naming no agent is anyone's", got)
	}
}

// A native agent that takes up a task naming none names itself on it; a
// failure to record that is only logged, the task is still under way.
func TestMarkTaskOngoingNamesTheAgentThatTookItUp(t *testing.T) {
	ctx := context.Background()
	for _, fail := range []error{nil, errors.New("database unavailable")} {
		rec := newEntryServer(t)
		store := &fakeSessions{nameErr: fail}
		rec.ps.SetAgentSessions(store)
		rec.ps.getTask = func(_ context.Context, id int64) (model.Task, error) {
			return model.Task{ID: id, Status: "notstarted"}, nil
		}
		rec.ps.updateStatus = func(_ context.Context, id int64, s string) (model.Task, error) {
			return model.Task{ID: id, Status: s}, nil
		}
		rec.ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		rec.ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})

		if err := rec.ps.MarkTaskOngoing(ctx, "acp1:a", 1); err != nil {
			t.Fatalf("MarkTaskOngoing = %v, want nil", err)
		}
		if fail == nil && store.named[1] != "codex-acp" {
			t.Errorf("named %q, want codex-acp, by the id it was started as, which a launch can start again", store.named[1])
		}
	}

	// A move that fails names nobody.
	rec := newEntryServer(t)
	store := &fakeSessions{}
	rec.ps.SetAgentSessions(store)
	rec.ps.getTask = func(_ context.Context, id int64) (model.Task, error) {
		return model.Task{ID: id, Status: "notstarted"}, nil
	}
	down := errors.New("database unavailable")
	rec.ps.updateStatus = func(context.Context, int64, string) (model.Task, error) { return model.Task{}, down }
	if err := rec.ps.MarkTaskOngoing(ctx, "acp1:a", 1); !errors.Is(err, down) || len(store.named) != 0 {
		t.Errorf("err %v, named %v; want the failure and nobody named", err, store.named)
	}
}

// A task that cannot be read is anyone's, as one naming no agent is.
func TestATaskThatCannotBeReadIsAnyones(t *testing.T) {
	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(&fakeSessions{})
	ps.getTask = func(context.Context, int64) (model.Task, error) {
		return model.Task{}, errors.New("database unavailable")
	}
	if got := ps.taskAgentID(context.Background(), 1); got != 0 {
		t.Errorf("taskAgentID = %d, want 0", got)
	}
}
