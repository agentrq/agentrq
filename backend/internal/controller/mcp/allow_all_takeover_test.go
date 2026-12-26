// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strconv"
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

// A live session keeps the task it is on, however many are taken up since, and
// its other ones go. A later task that may be its own is still not forgotten.
func TestALongRunKeepsItsAllowAll(t *testing.T) {
	for name, tc := range map[string]struct {
		later   func(*testing.T, *taskBoard)
		unasked bool
	}{
		"nothing else": {func(*testing.T, *taskBoard) {}, true},
		"its stream down meanwhile": {func(_ *testing.T, b *taskBoard) {
			b.ps.streaming["sess-agent"] = 0
			b.forgetAll()
			b.ps.streaming["sess-agent"] = 1
		}, false},
		"a helper's task, since forgotten": {func(t *testing.T, b *taskBoard) { b.cliSets(t, taskB) }, false},
		"a later one of its own, still open": {func(t *testing.T, b *taskBoard) {
			b.setStatus(t, taskB, "ongoing")
			b.replyTo(t, taskA)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			tc.later(t, b)
			b.forgetAll()
			b.forgetAll()
			if n, _ := b.remembered(); n > takenKept {
				t.Errorf("remembered %d, want at most %d", n, takenKept)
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

// Nor is a helper's task once only other sessions' take ups are remembered.
func TestAHelpersTaskForgottenAmongOtherSessions(t *testing.T) {
	b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
	b.setStatus(t, taskA, "ongoing")
	b.cliSets(t, taskB)
	other := callOn(namedSession(t, b.ps, "sess-two"))
	for i := range takenKept + 1 {
		b.ps.takeUp(other, entity.Task{ID: int64(1000 + i)})
	}
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// What may not be forgotten never holds up the rest.
func TestOnlyTasksInHandAreRemembered(t *testing.T) {
	b := newTaskBoard(t)
	b.ps.sessionTaken = map[string][]takenTask{}
	for i := range takenKept + 1 {
		id := "sess-" + strconv.Itoa(i)
		b.ps.takeUps++
		b.ps.streaming[id], b.ps.sessionTasks[id] = 1, int64(i+1)
		b.ps.sessionTaken[id] = []takenTask{{id: int64(i + 1), n: b.ps.takeUps}}
	}
	b.ps.forgetOldestLocked()
	if n, _ := b.remembered(); n != takenKept+1 {
		t.Errorf("remembered %d, want every one of the %d in hand", n, takenKept+1)
	}
	b.ps.sessionTasks["sess-7"], b.ps.sessionTasks["sess-3"] = 0, 0
	b.ps.forgetOldestLocked()
	if _, kept := b.ps.sessionTaken["sess-3"]; kept || b.ps.takenForgot != 4 {
		t.Errorf("forgot up to %d, want the oldest not in hand, 4", b.ps.takenForgot)
	}
	b.ps.sessionTasks["sess-0"] = 0
	b.ps.takeUp(callOn(b.ss), entity.Task{ID: 9000})
	if b.ps.takenForgot != 4 {
		t.Errorf("forgot up to %d once an older one went, want 4 still", b.ps.takenForgot)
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

// givenBackOnAsking makes the task the agent's again as its card is posted.
func (b *taskBoard) givenBackOnAsking() {
	post := b.ps.reply
	b.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
		b.task(taskA).Assignee = "agent"
		return post(ctx, chatID, text, a, metadata)
	}
}

// A task a helper set ongoing may still run once the human takes it over: its
// commands are not answered by the allow-all of the session's own.
func TestATaskTakenFromAHelperStopsAllowAll(t *testing.T) {
	b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
	b.setStatus(t, taskA, "ongoing")
	b.cliSets(t, taskB)
	b.task(taskB).Assignee = "human"
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// wantStillWaiting is req-1 waiting for the person, no answer given.
func (b *taskBoard) wantStillWaiting(t *testing.T) {
	t.Helper()
	if len(b.link.delivered) != 0 {
		t.Errorf("the agent was answered %q, want the person to answer", <-b.link.delivered)
	}
	if b.ps.askedBy("req-1") == "" {
		t.Error("the request no longer waits")
	}
}

// A command that waited while the human had the task is theirs to answer, also
// once the task is the agent's again and its stream reopens. Turning allow-all
// on answers it, and so does the person.
func TestACommandAskedWhileTheHumanHadTheTaskStaysAsked(t *testing.T) {
	ctx := context.Background()
	asks := map[string]func(*testing.T, *taskBoard){
		"asked meanwhile": func(t *testing.T, b *taskBoard) {
			b.task(taskA).Assignee = "human"
			b.runCommand(t)
		},
		"asked meanwhile, over a link": func(t *testing.T, b *taskBoard) {
			b.task(taskA).Assignee = "human"
			b.ps.relayPermissionRequest(ctx, "sess-agent", agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash"})
		},
		"given back as it was asked": func(t *testing.T, b *taskBoard) {
			b.task(taskA).Assignee = "human"
			b.givenBackOnAsking()
			b.runCommand(t)
		},
		"given back as it was asked, over a link": func(t *testing.T, b *taskBoard) {
			b.task(taskA).Assignee = "human"
			b.givenBackOnAsking()
			b.ps.relayPermissionRequest(ctx, "sess-agent", agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash"})
		},
		"asked before": func(t *testing.T, b *taskBoard) {
			b.task(taskA).AllowAllCommands = false
			b.runCommand(t)
			b.task(taskA).AllowAllCommands = true
			b.ps.LeaveRequestsToHuman(ctx, taskA) // still the agent's: nothing is marked
			if markedLeft(*b.task(taskA), "req-1") {
				t.Error("marked while the agent has the task")
			}
			b.task(taskA).Assignee = "human"
			b.ps.LeaveRequestsToHuman(ctx, taskA)
		},
		"taken over as it was asked": func(t *testing.T, b *taskBoard) {
			b.task(taskA).AllowAllCommands = false
			post := b.ps.reply
			b.ps.reply = func(ctx context.Context, chatID, text string, a []entity.Attachment, metadata any) (int64, error) {
				b.task(taskA).AllowAllCommands, b.task(taskA).Assignee = true, "human"
				return post(ctx, chatID, text, a, metadata)
			}
			b.runCommand(t)
		},
	}
	for name, ask := range asks {
		t.Run(name, func(t *testing.T) {
			b := newTaskBoard(t, allowingAll(agentTask(taskA, "notstarted")))
			b.setStatus(t, taskA, "ongoing")
			ask(t, b)
			b.wantAsked(t, taskA)
			b.task(taskA).Assignee = "agent"
			b.ps.streamOpened(ctx, "sess-agent")
			b.wantStillWaiting(t)

			if n := b.ps.AllowOutstandingRequests(ctx, taskA); n != 1 {
				t.Errorf("turning allow-all on allowed %d requests, want 1", n)
			}
			awaitVerdict(t, b.link, "req-1=allow")
		})
	}
}

// A server started since knows no request: the card says whose it is.
func TestACommandAskedAgainAfterARestartStaysAsked(t *testing.T) {
	ctx := context.Background()
	named := agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash", TaskID: monoflake.ID(taskA).String()}
	for name, ask := range map[string]func(*testing.T, *taskBoard){
		"a notification": func(t *testing.T, b *taskBoard) { relayThroughMiddleware(t, b.ps, middlewareRequest(b.ss, named)) },
		"a link":         func(_ *testing.T, b *taskBoard) { b.ps.relayPermissionRequest(ctx, "sess-agent", named) },
	} {
		t.Run(name, func(t *testing.T) {
			b := newTaskBoard(t, allowingAll(agentTask(taskA, "ongoing")))
			b.task(taskA).Assignee = "human"
			ask(t, b)
			before := b.task(taskA)
			before.Assignee = "agent"

			b = newTaskBoard(t, *before)
			ask(t, b)
			b.wantAsked(t, taskA)
			b.ps.streamOpened(ctx, "sess-agent")
			b.wantStillWaiting(t)
		})
	}
}

// Only a card that still waits is marked, and a failure to mark is no answer.
func TestLeavingARequestToTheHuman(t *testing.T) {
	ctx := context.Background()
	b := newTaskBoard(t, humanTask(taskA, "ongoing"))
	marked := 0
	b.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { marked++; return errors.New("no database") }

	b.ps.LeaveRequestsToHuman(ctx, taskA) // nothing waits
	b.ps.requestTaskIDs["req-1"] = taskA
	b.ps.LeaveRequestsToHuman(ctx, taskA) // answered meanwhile
	b.ps.permissionResponses["req-1"] = 700
	b.ps.claimVerdict("req-1")
	b.ps.LeaveRequestsToHuman(ctx, taskA) // being answered
	if marked != 0 {
		t.Errorf("marked %d cards, want none", marked)
	}
	b.ps.releaseVerdict("req-1")

	m := NewManager(nil)
	m.LeaveRequestsToHuman(ctx, 100, taskA) // no server here
	m.servers[100] = b.ps
	m.LeaveRequestsToHuman(ctx, 100, taskA)
	if marked != 1 {
		t.Errorf("marked %d cards, want 1", marked)
	}
	if !b.ps.claimVerdict("req-1") {
		t.Error("the person can no longer answer")
	}
}

// Another command, or a card already answered, leaves nothing to the human.
func TestOnlyItsOwnWaitingCardLeavesACommandToTheHuman(t *testing.T) {
	card := func(raw string) entity.Task {
		return entity.Task{Assignee: "agent", Messages: []entity.Message{{}, {MetadataJSON: []byte(raw)}}}
	}
	for raw, want := range map[string]bool{
		`{"requestId":"req-1","status":"pending","leftToHuman":true}`: true,
		`{"requestId":"req-1","status":"pending"}`:                    false,
		`{"requestId":"req-2","status":"pending","leftToHuman":true}`: false,
		`{"requestId":"req-1","status":"allow","leftToHuman":true}`:   false,
	} {
		if got := leftToHuman(card(raw), "req-1"); got != want {
			t.Errorf("%s: left to the human %v, want %v", raw, got, want)
		}
	}
}
