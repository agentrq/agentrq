// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// A running task the human assigns to themselves has its commands asked for,
// until it is the agent's again.
func TestAllowAllStopsWhileTheHumanHasTheTask(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    []string // who the task is assigned to, in turn
		unasked bool
	}{
		{"taken over", []string{"human"}, false},
		{"given back", []string{"human", "agent"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")))
			b.setStatus(t, taskA, "ongoing")
			for _, assignee := range tc.then {
				b.task(taskA).Assignee = assignee
			}
			b.runCommand(t)
			if tc.unasked {
				b.wantUnasked(t, taskA)
				return
			}
			b.wantAsked(t, taskA)
		})
	}
}

// Neither a request naming the human's task, nor one taken on trust, nor
// allow-all turned on for it while a request waits, is answered for the agent.
func TestNothingAnswersForTheHumansTask(t *testing.T) {
	ctx := context.Background()
	theirs := allowingAll(namedTask(taskA, "ongoing", "claude-code"))
	theirs.Assignee = "human"
	b := boardBesideCodex(t, theirs)

	naming := agentlink.PermissionRequest{TaskID: monoflake.ID(taskA).String()}
	for name, p := range map[string]agentlink.PermissionRequest{"naming it": naming, "on trust": {}} {
		if b.ps.allowsAll(ctx, "sess-agent", p, theirs) {
			t.Errorf("%s: allow-all answered for the human's task", name)
		}
		agents := theirs
		agents.Assignee = "agent"
		if !b.ps.allowsAll(ctx, "sess-agent", p, agents) {
			t.Errorf("%s: allow-all did not answer for the agent's", name)
		}
	}

	b.task(taskA).AllowAllCommands = false
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.task(taskA).AllowAllCommands = true
	if n := b.ps.AllowOutstandingRequests(ctx, taskA); n != 0 {
		t.Errorf("allowed %d requests, want the person to answer", n)
	}
}

// remembered counts the take ups kept, and the lists holding them.
func (b *taskBoard) remembered() (takeUps, lists int) {
	b.ps.sessionTasksMu.RLock()
	defer b.ps.sessionTasksMu.RUnlock()
	for _, tasks := range b.ps.sessionTaken {
		takeUps += len(tasks)
	}
	return takeUps, len(b.ps.sessionTaken)
}

// forgetAll makes enough other take ups that every earlier one is forgotten.
func (b *taskBoard) forgetAll() {
	for i := range takenKept {
		b.ps.noteMessaged(entity.Task{ID: int64(1000 + i)})
	}
}

// The take ups remembered are bounded, over every session, and a list left
// empty goes with them.
func TestTheTakeUpsRememberedAreBounded(t *testing.T) {
	b := newTaskBoard(t)
	other := namedSession(t, b.ps, "sess-two")
	b.ps.takeUp(callOn(other), entity.Task{ID: 1})
	for i := range takenKept - 1 {
		b.ps.takeUp(callOn(b.ss), entity.Task{ID: int64(2 + i)})
	}
	if n, lists := b.remembered(); n != takenKept || lists != 2 {
		t.Fatalf("remembered %d in %d lists, want %d in 2", n, lists, takenKept)
	}

	b.ps.takeUp(callOn(b.ss), entity.Task{ID: 5000})
	if n, lists := b.remembered(); n != takenKept || lists != 1 {
		t.Errorf("after one more: %d in %d lists, want %d in 1", n, lists, takenKept)
	}
	b.ps.noteMessaged(entity.Task{ID: 5001})
	if n, _ := b.remembered(); n != takenKept {
		t.Errorf("after a message: %d, want %d", n, takenKept)
	}
	// The oldest went first.
	if first := b.ps.sessionTaken["sess-agent"][0].id; first != 3 {
		t.Errorf("the oldest kept is %d, want 3", first)
	}

	// Taken up by another session, a task leaves a list empty.
	b.ps.takeUp(callOn(other), entity.Task{ID: 6000})
	b.ps.takeUp(callOn(b.ss), entity.Task{ID: 6000})
	if _, kept := b.ps.sessionTaken["sess-two"]; kept {
		t.Error("an empty list is kept")
	}
}

// A session is not trusted for another task once the one it took up may have
// been forgotten: parked, that one is in no list of ongoing tasks. A session
// first seen since has lost nothing.
func TestASessionIsNotTrustedPastWhatIsForgotten(t *testing.T) {
	b := boardBesideCodex(t, agentTask(taskB, "notstarted"), allowingAll(namedTask(taskA, "ongoing", "claude-code")))
	b.task(taskA).Status = "notstarted"
	b.setStatus(t, taskB, "ongoing")
	b.setStatus(t, taskB, "blocked")
	b.task(taskA).Status = "ongoing"
	putOn(b.ps, "sess-agent", taskA)

	b.forgetAll()
	b.runCommand(t)
	b.wantAsked(t, taskA)

	b.ps.streamedSince("sess-new")
	if b.ps.takenByAnotherSince("sess-new", *b.task(taskA)) {
		t.Error("a session first seen since is not trusted")
	}
}

// Forgetting older take ups changes nothing for a task still remembered.
func TestARememberedTakeUpStillAnswers(t *testing.T) {
	b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")))
	b.ps.takeUp(callOn(b.ss), entity.Task{ID: 999})
	b.forgetAll()
	b.setStatus(t, taskA, "ongoing")
	b.runCommand(t)
	b.wantUnasked(t, taskA)
}
