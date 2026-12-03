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
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Each agent is a lane of its own: busy only with a task of its own, or one
// naming nobody, which is held against all. With one agent, or none, the
// workspace is one lane, as it always was.
func TestRoomForGivesEachAgentItsOwnLane(t *testing.T) {
	store := &fakeSessions{}
	codexID, geminiID := store.AgentID("codex"), store.AgentID("gemini-cli")
	onCodex := []model.Task{{ID: 5, Status: "ongoing", AgentID: codexID}}
	unnamed := []model.Task{{ID: 6, Status: "ongoing"}}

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
		ongoing []model.Task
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
	ps.listTasks = func(context.Context, ListTasksFilter) ([]model.Task, error) {
		return nil, errors.New("database unavailable")
	}
	if !ps.HasRoomFor(ctx, 7) {
		t.Error("listing failed: no room, want room")
	}
	ps.listTasks = func(_ context.Context, f ListTasksFilter) ([]model.Task, error) {
		if len(f.Status) != 1 || f.Status[0] != "ongoing" || f.Limit != 0 {
			t.Errorf("listed %+v, want every ongoing task", f)
		}
		return []model.Task{{ID: 5, Status: "ongoing", AgentID: store.AgentID("codex")}}, nil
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
	busy := []model.Task{{ID: 5, Status: "ongoing", AgentID: store.AgentID("codex")}}
	ps.listTasks = func(context.Context, ListTasksFilter) ([]model.Task, error) { return busy, nil }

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
	busy = []model.Task{{ID: 6, Status: "ongoing"}}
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

	ps.listTasks = func(context.Context, ListTasksFilter) ([]model.Task, error) {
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

	working := model.Task{ID: 5, Status: "ongoing", Assignee: "agent", AgentID: store.AgentID("codex")}
	codexNext := model.Task{ID: 7, Status: "notstarted", Assignee: "agent", AgentID: store.AgentID("codex")}
	anyone := model.Task{ID: 8, Status: "notstarted", Assignee: "agent"}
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
	failing := listTasksFunc(func(ctx context.Context, req entity.ListTasksRequest, uid int64) ([]model.Task, error) {
		if len(req.Status) == 1 && req.Status[0] == "ongoing" {
			if ongoingLists++; ongoingLists > 1 {
				return nil, errors.New("database unavailable")
			}
		}
		return inner(ctx, req, uid)
	})
	if got := ps.pollOnce(failing); got != 0 {
		t.Errorf("offered %d with the ongoing tasks unreadable, want nothing", got)
	}
}
