// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Each agent is a lane of its own: busy only with a task of its own, or one
// naming nobody, which is held against all. With one agent, or none, the
// workspace is one lane, as it always was.
func TestRoomForGivesEachAgentItsOwnLane(t *testing.T) {
	store := &fakeSessions{}
	codexID, geminiID := store.AgentID("codex"), store.AgentID("gemini-cli")
	onCodex := []entity.Task{{ID: 5, Status: "ongoing", ChosenAgentID: codexID}}
	unnamed := []entity.Task{{ID: 6, Status: "ongoing"}}

	ps, _ := newLinkServer(t)
	ps.SetAgentSessions(store)
	if got, ok := ps.roomFor(0, nil); !ok || got.Agent != "" {
		t.Errorf("no agent, nothing ongoing: %+v %v, want room and no agent", got, ok)
	}
	if _, ok := ps.roomFor(codexID, nil); ok {
		t.Error("no agent: a task naming Codex has room, want none until Codex is here")
	}

	ps.AttachAgentLink(&fakeLink{id: "acp1:a", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	if got, ok := ps.roomFor(0, nil); !ok || got.Agent != "codex-acp" {
		t.Errorf("one agent, idle: %+v %v, want Codex", got, ok)
	}
	if _, ok := ps.roomFor(geminiID, onCodex); ok {
		t.Error("one agent, busy: room, want none")
	}

	ps.AttachAgentLink(&fakeLink{id: "acp1:b", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	for _, c := range []struct {
		name    string
		agentID int64
		ongoing []entity.Task
		want    string // "" for no room
	}{
		{"an unnamed task beside busy Codex", 0, onCodex, "gemini"},
		{"Codex's own task while it is busy", codexID, onCodex, ""},
		{"Gemini's task while Codex is busy", geminiID, onCodex, "gemini"},
		{"anything while an unnamed task is ongoing", geminiID, unnamed, ""},
		{"a task naming an agent not here", store.AgentID("claude-acp"), nil, ""},
		{"an unnamed task, all idle", 0, nil, "codex-acp"},
	} {
		got, ok := ps.roomFor(c.agentID, c.ongoing)
		if ok != (c.want != "") || got.Agent != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got.Agent, ok, c.want)
		}
	}
}

// HasRoomFor answers for the agent the task names, leaving the task itself
// out; a workspace it cannot read counts as room.
func TestHasRoomFor(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	namingTasks(ps, store, map[int64]string{5: "codex", 7: "codex", 8: "gemini-cli"})
	codexAndGemini(ps)

	if !ps.HasRoomFor(ctx, 7) {
		t.Error("nothing to list with: no room, want room")
	}
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return nil, errors.New("database unavailable")
	}
	if !ps.HasRoomFor(ctx, 7) {
		t.Error("listing failed: no room, want room")
	}
	ps.listTasks = func(_ context.Context, f ListTasksFilter) ([]entity.Task, error) {
		if len(f.Status) != 1 || f.Status[0] != "ongoing" || f.Assignee != "agent" || f.Limit != 0 {
			t.Errorf("listed %+v, want every ongoing agent task: the human's hold no lane", f)
		}
		return []entity.Task{{ID: 5, Status: "ongoing", ChosenAgentID: store.AgentID("codex")}}, nil
	}
	if ps.HasRoomFor(ctx, 7) {
		t.Error("Codex busy with 5: room for Codex's 7, want none")
	}
	if !ps.HasRoomFor(ctx, 8) {
		t.Error("Codex busy with 5: no room for Gemini's 8, want room")
	}
	if !ps.HasRoomFor(ctx, 5) {
		t.Error("task 5 counted against itself")
	}
}

// With several agents attached, a task naming none goes to one free agent and
// is named to it, so no two start it; with nobody free, the task already held,
// or the workspace unreadable, it goes out as before.
func TestAnUnnamedTaskIsClaimedByOneFreeAgent(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	namingTasks(ps, store, map[int64]string{5: "codex"})
	codex, gemini := codexAndGemini(ps)
	busy := []entity.Task{{ID: 5, Status: "ongoing", ChosenAgentID: store.AgentID("codex")}}
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return busy, nil }

	ps.SendChannelNotification(ctx, 3, "task")
	if store.named[3] != "gemini" {
		t.Errorf("task 3 named %q, want gemini, the free agent, by the id it was started as", store.named[3])
	}
	if got, _, _ := gemini.recorded(); len(got) != 1 || got[0] != fmtTask(3, "task") {
		t.Errorf("gemini got %v, want task 3", got)
	}
	if got, _, _ := codex.recorded(); len(got) != 0 {
		t.Errorf("busy codex got %v, want nothing", got)
	}

	// Nobody free: an unnamed task ongoing is held against both.
	busy = []entity.Task{{ID: 6, Status: "ongoing"}}
	if got := ps.claimUnnamed(ctx, 4); got != 0 || store.named[4] != "" {
		t.Errorf("claimed %d, named %q; want neither with nobody free", got, store.named[4])
	}
	busy = nil

	// Held by a link: it stays with that one.
	codex.owns = map[int64]bool{9: true}
	if got := ps.claimUnnamed(ctx, 9); got != 0 {
		t.Errorf("claimed %d for a task a link holds, want 0", got)
	}
	// Held by an MCP session: likewise.
	ps.sessionTasks = map[string]int64{"s1": 10}
	if got := ps.claimUnnamed(ctx, 10); got != 0 {
		t.Errorf("claimed %d for a task an MCP session holds, want 0", got)
	}
	// Free and unheld: claimed, by id.
	if got := ps.claimUnnamed(ctx, 11); got != store.AgentID("codex-acp") {
		t.Errorf("claimed %d, want Codex's id", got)
	}

	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return nil, errors.New("database unavailable")
	}
	if got := ps.claimUnnamed(ctx, 12); got != 0 {
		t.Errorf("claimed %d with the workspace unreadable, want 0", got)
	}
}

// One agent busy is the whole workspace busy; with several, the queue offers
// what a free agent can take: its own tasks and unnamed ones, never the busy
// agent's.
func TestPollOnceOffersToAFreeAgentBesideABusyOne(t *testing.T) {
	ps := pushServer(t)
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	ps.lastUpdateCheckAt = time.Now()
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	ps.AttachAgentLink(&fakeLink{id: "acp1:a", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})

	working := entity.Task{ID: 5, Status: "ongoing", Assignee: "agent", ChosenAgentID: store.AgentID("codex")}
	codexNext := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent", ChosenAgentID: store.AgentID("codex")}
	anyone := entity.Task{ID: 8, Status: "notstarted", Assignee: "agent"}
	if got := ps.pollOnce(pendingTaskRepo(working, codexNext, anyone)); got != 0 {
		t.Errorf("one agent, busy: offered %d, want nothing", got)
	}

	ps.AttachAgentLink(&fakeLink{id: "acp1:b", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	if got := ps.pollOnce(pendingTaskRepo(working, codexNext, anyone)); got != 8 {
		t.Errorf("Codex busy, Gemini free: offered %d, want 8, not Codex's 7", got)
	}

	// The ongoing tasks cannot be listed: nothing is offered.
	ongoingLists := 0
	inner := pendingTaskRepo(working, codexNext, anyone)
	failing := listTasksFunc(func(ctx context.Context, req ListTasksFilter) ([]entity.Task, error) {
		if len(req.Status) == 1 && req.Status[0] == "ongoing" {
			if ongoingLists++; ongoingLists > 1 {
				return nil, errors.New("database unavailable")
			}
		}
		return inner(ctx, req)
	})
	if got := ps.pollOnce(failing); got != 0 {
		t.Errorf("offered %d with the ongoing tasks unreadable, want nothing", got)
	}
}

// A fork names its source's agent, so it has room only while that agent is
// free; the source itself, ongoing, keeps it busy.
func TestAForkHasRoomOnlyWhenItsSourcesAgentIsFree(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	namingTasks(ps, store, map[int64]string{5: "codex"})
	codexAndGemini(ps)
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return []entity.Task{{ID: 5, Status: "ongoing", ChosenAgentID: store.AgentID("codex")}}, nil
	}

	if ps.HasRoomForFork(ctx, 5) {
		t.Error("Codex busy with 5: room for a fork of 5, which goes to Codex; want none")
	}
	if !ps.HasRoomForFork(ctx, 6) {
		t.Error("a fork of 6, which names nobody: no room beside busy Codex, want Gemini's")
	}
}

// An ongoing task naming no agent is already some agent's, one that took it
// up before tasks were named or before a restart: a follow-up is not claimed
// for whichever agent is free, which would name the task to it for good.
func TestAFollowUpOnAnOngoingUnnamedTaskIsNotClaimed(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Status: "ongoing"}, nil
	}
	codexAndGemini(ps)
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, nil }

	ps.SendChannelNotification(ctx, 3, "a follow-up")
	if store.named[3] != "" {
		t.Errorf("ongoing task 3 named %q by a follow-up, want left as it is", store.named[3])
	}
}

// /clear reaches only Claude Code, so it goes out only with a task going
// there: one naming it, or, naming none, one Claude Code is the free agent
// for. A task for another agent must not wipe Claude Code's context, which
// may be its own task's.
func TestTheClearGoesOutOnlyWithATaskForClaudeCode(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	ps.done = make(chan struct{})
	close(ps.done) // no settle wait
	cleared := 0
	ps.prepareTerminal = func(context.Context, TerminalPrep) error { cleared++; return nil }
	store := &fakeSessions{}
	namingTasks(ps, store, map[int64]string{1: "codex", 2: "claude-code"})
	ps.AttachAgentLink(&fakeLink{id: "acp1:0", free: 1})
	ps.HandleAgentIdentity(ctx, "acp1:0", agentlink.IdentityReport{Agent: "claude-code", Name: "claude-code"})
	ps.AttachAgentLink(&fakeLink{id: "acp1:a", free: 1})
	ps.HandleAgentIdentity(ctx, "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	var ongoing []entity.Task
	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return ongoing, nil }

	for _, c := range []struct {
		name    string
		taskID  int64
		ongoing []entity.Task
		want    int // clears so far
	}{
		{"a task naming Codex", 1, nil, 0},
		{"a task naming Claude Code", 2, nil, 1},
		{"an unnamed task while Claude Code is busy", 3, []entity.Task{{ID: 2, Status: "ongoing", ChosenAgentID: store.AgentID("claude-code")}}, 1},
		{"an unnamed task, Claude Code free", 4, nil, 2},
	} {
		ongoing = c.ongoing
		ps.PrepareTerminalForTask(ctx, c.taskID, true)
		if cleared != c.want {
			t.Errorf("%s: %d clears, want %d", c.name, cleared, c.want)
		}
	}

	ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) {
		return nil, errors.New("database unavailable")
	}
	ps.PrepareTerminalForTask(ctx, 5, true)
	if cleared != 2 {
		t.Errorf("%d clears with the workspace unreadable, want still 2: whose task it is is unknown", cleared)
	}
}

// With one agent the workspace is one lane, and an unnamed task's clear goes
// out as it always did.
func TestTheClearGoesOutWithOneAgent(t *testing.T) {
	ctx := context.Background()
	ps, _ := newLinkServer(t)
	ps.done = make(chan struct{})
	close(ps.done)
	cleared := 0
	ps.prepareTerminal = func(context.Context, TerminalPrep) error { cleared++; return nil }
	namingTasks(ps, &fakeSessions{}, nil)
	attachLink(ps, "acp1:a")

	ps.PrepareTerminalForTask(ctx, 7, true)
	if cleared != 1 {
		t.Errorf("%d clears, want 1", cleared)
	}
}

// A task handed to another agent is forgotten by every link, so the agent
// that left it starts afresh if it comes back.
func TestReleaseTaskReachesEveryLink(t *testing.T) {
	ps, _ := newLinkServer(t)
	a, b := attachLink(ps, "acp1:a"), attachLink(ps, "acp1:b")

	ps.ReleaseTask(context.Background(), 9)
	for _, l := range []*fakeLink{a, b} {
		l.mu.Lock()
		got := l.released
		l.mu.Unlock()
		if len(got) != 1 || got[0] != 9 {
			t.Errorf("%s released %v, want task 9", l.id, got)
		}
	}
}

// A task a link already has a turn for is in the agent's hands before it is
// ongoing: offered again, the agent ran it twice, the second time unseen by
// the composer. It is not offered, and it holds its agent's lane.
func TestPollOnceNeverOffersATaskALinkHolds(t *testing.T) {
	ps := pushServer(t)
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	ps.lastUpdateCheckAt = time.Now()
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	codex := &fakeLink{id: "acp1:a", free: 0, holds: map[int64]bool{7: true}}
	ps.AttachAgentLink(codex)
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})

	// Claimed by Codex when it was handed over, as every push to a link is.
	held := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent", ChosenAgentID: store.AgentID("codex")}
	next := entity.Task{ID: 8, Status: "notstarted", Assignee: "agent"}
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 0 {
		t.Errorf("one agent holding 7: offered %d, want nothing", got)
	}
	if tasks, _, _ := codex.recorded(); len(tasks) != 0 {
		t.Errorf("the link was handed %q, want nothing", tasks)
	}

	// A second agent is free: it gets the next task, never the held one.
	ps.AttachAgentLink(&fakeLink{id: "acp1:b", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 8 {
		t.Errorf("Codex holding 7, Gemini free: offered %d, want 8", got)
	}

	// Once the turn is over and the task still not started, it is offered.
	codex.holds = nil
	if got := ps.pollOnce(pendingTaskRepo(held)); got != 7 {
		t.Errorf("no longer held: offered %d, want 7", got)
	}
}

// A held task naming no agent (pushed while no agent was free to claim it)
// holds only its holder's lane: counted against every lane, it left a free
// agent idle.
func TestPollOnceCountsAnUnnamedHeldTaskAgainstItsHolderOnly(t *testing.T) {
	ps := pushServer(t)
	ps.agentIdentities = make(map[string]agentlink.ClientInfo)
	ps.lastUpdateCheckAt = time.Now()
	store := &fakeSessions{}
	ps.SetAgentSessions(store)
	codex := &fakeLink{id: "acp1:a", free: 0, holds: map[int64]bool{7: true}}
	ps.AttachAgentLink(codex)
	held := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}
	next := entity.Task{ID: 8, Status: "notstarted", Assignee: "agent"}

	// One agent, named or not yet: one lane, which the held task fills.
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 0 {
		t.Errorf("the only link, unnamed, holding 7: offered %d, want nothing", got)
	}
	ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "codex-acp", Name: "codex"})
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 0 {
		t.Errorf("the only agent holding 7: offered %d, want nothing", got)
	}

	ps.AttachAgentLink(&fakeLink{id: "acp1:b", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:b", agentlink.IdentityReport{Agent: "gemini", Name: "gemini-cli"})
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 8 {
		t.Errorf("Codex holding unnamed 7, Gemini free: offered %d, want 8", got)
	}
	forCodex := entity.Task{ID: 9, Status: "notstarted", Assignee: "agent", ChosenAgentID: store.AgentID("codex")}
	if got := ps.pollOnce(pendingTaskRepo(held, forCodex)); got != 0 {
		t.Errorf("Codex holding unnamed 7: offered %d, want Codex's own task 9 to wait", got)
	}

	// A holder that never said which agent it is holds no lane it can be
	// told by; its own Dispatch keeps a second turn off it.
	ps.AttachAgentLink(&fakeLink{id: "acp1:c", free: 1})
	ps.HandleAgentIdentity(context.Background(), "acp1:c", agentlink.IdentityReport{Agent: "claude-acp", Name: "claude"})
	ps.agentIdentitiesMu.Lock()
	delete(ps.agentIdentities, "acp1:a")
	ps.agentIdentitiesMu.Unlock()
	if got := ps.pollOnce(pendingTaskRepo(held, next)); got != 8 {
		t.Errorf("an unnamed holder of 7, Gemini free: offered %d, want 8", got)
	}
}
