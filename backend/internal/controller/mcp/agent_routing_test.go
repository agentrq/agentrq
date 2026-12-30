// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
)

// namingTasks has ps read each task as naming the agent agentOf gives it, by
// the id the store files that name under.
func namingTasks(ps *WorkspaceServer, store *fakeSessions, agentOf map[int64]string) {
	ps.SetAgentSessions(store)
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Status: "notstarted", ChosenAgentID: store.AgentID(agentOf[id])}, nil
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

// A message on a task assigned to the human reaches no agent, link or MCP
// client, whatever its status, nor does one on a paused task; the same message
// on an agent's task does.
func TestAPushOnAHumansTaskReachesNoAgent(t *testing.T) {
	ps := pushServer(t)
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	// Reached once per session notified: only for the agent's task.
	tokens.EXPECT().ValidateToken("a-session-id-longer-than-twelve").Return(nil, errNotTheRealThing).Times(1)
	ps.tokenSvc = tokens
	ps.SetAgentSessions(&fakeSessions{})
	tasks := map[int64]entity.Task{
		1: {ID: 1, Status: "notstarted", Assignee: "human"},
		2: {ID: 2, Status: "ongoing", Assignee: "human"},
		3: {ID: 3, Status: "blocked", Assignee: "human"},
		4: {ID: 4, Status: "ongoing", Assignee: "agent"},
		5: {ID: 5, Status: "paused", Assignee: "agent"},
	}
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) { return tasks[id], nil }
	l := attachLink(ps, "acp1:a")
	namedSession(t, ps, "a-session-id-longer-than-twelve")

	for id := int64(1); id <= 5; id++ {
		ps.SendChannelNotification(context.Background(), id, "reply")
	}
	if got, _, _ := l.recorded(); len(got) != 1 || got[0] != fmtTask(4, "reply") {
		t.Fatalf("the link got %v, want the agent's task 4 alone", got)
	}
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

	waiting := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent", ChosenAgentID: store.AgentID("gemini")}
	mine := entity.Task{ID: 8, Status: "notstarted", Assignee: "agent", ChosenAgentID: store.AgentID("codex")}
	if got := ps.pollOnce(pendingTaskRepo(waiting, mine)); got != 8 {
		t.Errorf("offered %d, want 8: Gemini's task waits for Gemini", got)
	}
	if got := ps.pollOnce(pendingTaskRepo(waiting)); got != 0 {
		t.Errorf("offered %d, want nothing while only Gemini's task waits", got)
	}
	anyone := entity.Task{ID: 9, Status: "notstarted", Assignee: "agent"}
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
		rec.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
			return entity.Task{ID: id, Status: "notstarted"}, nil
		}
		rec.ps.updateStatus = func(_ context.Context, id int64, s string) (entity.Task, error) {
			return entity.Task{ID: id, Status: s}, nil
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
	rec.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Status: "notstarted"}, nil
	}
	down := errors.New("database unavailable")
	rec.ps.updateStatus = func(context.Context, int64, string) (entity.Task, error) { return entity.Task{}, down }
	if err := rec.ps.MarkTaskOngoing(ctx, "acp1:a", 1); !errors.Is(err, down) || len(store.named) != 0 {
		t.Errorf("err %v, named %v; want the failure and nobody named", err, store.named)
	}
}

// A task that cannot be read is anyone's, as one naming no agent is.
func TestATaskThatCannotBeReadIsAnyones(t *testing.T) {
	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(&fakeSessions{})
	ps.getTask = func(context.Context, int64) (entity.Task, error) {
		return entity.Task{}, errors.New("database unavailable")
	}
	if got := ps.taskAgentID(context.Background(), 1); got != 0 {
		t.Errorf("taskAgentID = %d, want 0", got)
	}
}

// An ongoing agent task whose agent has left goes to an agent still here, and
// is named to it, so a reply after switching agents is not lost: a free agent,
// else the first. One whose agent is here, still held, not ongoing or the
// human's, or with nobody here, stays put; the push follows the agent the
// task names afterwards.
func TestAnOngoingTaskWhoseAgentLeftGoesToOneHere(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	agentOf := map[int64]string{1: "claude-code", 2: "codex", 3: "claude-code", 4: "claude-code", 5: "claude-code", 6: "claude-code", 7: "claude-code", 8: "claude-code"}
	statusOf := map[int64]string{6: "completed"}
	assigneeOf := map[int64]string{7: "human"}
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		name := agentOf[id]
		if n, ok := store.named[id]; ok {
			name = n
		}
		return entity.Task{ID: id, Status: cmp.Or(statusOf[id], "ongoing"), Assignee: cmp.Or(assigneeOf[id], "agent"), ChosenAgentID: store.AgentID(name)}, nil
	}
	claude := store.AgentID("claude-code")

	// Nobody here: nothing to hand it to, and it keeps its agent.
	if got := ps.takeOverTask(ctx, 1, claude); got != claude || len(store.named) != 0 {
		t.Fatalf("took over to %d, named %v; want it kept with nobody here", got, store.named)
	}

	codex := &fakeLink{id: "acp1:a", free: 1}
	ps.AttachAgentLink(codex)
	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})

	ps.SendChannelNotification(ctx, 1, "reply")
	if got, _, _ := codex.recorded(); len(got) != 1 || got[0] != fmtTask(1, "reply") {
		t.Errorf("codex got %v, want the reply on Claude Code's task", got)
	}
	if store.named[1] != "codex-acp" || store.namedFrom != claude {
		t.Errorf("named %q from %d; want codex-acp, moved from Claude Code", store.named[1], store.namedFrom)
	}

	// Its agent is here; or it is completed, or the human's: it stays.
	for _, id := range []int64{2, 6, 7} {
		ps.SendChannelNotification(ctx, id, "reply")
		if _, ok := store.named[id]; ok {
			t.Errorf("task %d renamed to %q, want it kept", id, store.named[id])
		}
	}

	// Still held by a link, as through a reconnect: it stays.
	codex.owns = map[int64]bool{8: true}
	if got := ps.takeOverTask(ctx, 8, claude); got != claude {
		t.Errorf("took over a held task to %d, want it kept", got)
	}
	codex.owns = nil

	// Several here: the free one, Gemini, while Codex is busy.
	gemini := &fakeLink{id: "acp1:b", free: 1}
	ps.AttachAgentLink(gemini)
	ps.HandleAgentIdentity(ctx, "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 2, Status: "ongoing", ChosenAgentID: store.AgentID("codex")}}, nil
	}
	if got := ps.takeOverTask(ctx, 3, claude); got != store.AgentID("gemini") || store.named[3] != "gemini" {
		t.Errorf("took over to %d, named %q; want Gemini, the free agent", got, store.named[3])
	}

	// The workspace unreadable: the first agent.
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return nil, errors.New("database unavailable")
	}
	if got := ps.takeOverTask(ctx, 4, claude); got != store.AgentID("codex-acp") || store.named[4] != "codex-acp" {
		t.Errorf("took over to %d, named %q; want Codex, the first agent", got, store.named[4])
	}

	// The rename not written: the task still names Claude Code, and so does
	// the push, rather than an agent the task does not name.
	store.nameErr = errors.New("database unavailable")
	if got := ps.takeOverTask(ctx, 5, claude); got != claude {
		t.Errorf("took over to %d with the rename failed, want Claude Code, which the task still names", got)
	}
}
