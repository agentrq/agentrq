// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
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

// giveBack assigns a task to the agent again, as the controller does.
func (b *taskBoard) giveBack(id int64) {
	now := time.Now()
	b.task(id).Assignee, b.task(id).GivenBackAt = "agent", &now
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
			b.ps.relayPermissionRequest(ctx, "sess-agent", agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash"}, clientIdentity{})
		},
		"asked before": func(t *testing.T, b *taskBoard) {
			b.task(taskA).AllowAllCommands = false
			b.runCommand(t)
			b.task(taskA).AllowAllCommands = true
			b.task(taskA).Assignee = "human"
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
			b.giveBack(taskA)
			b.ps.streamOpened(ctx, "sess-agent")
			b.wantStillWaiting(t)

			if n := b.ps.AllowOutstandingRequests(ctx, taskA); n != 1 {
				t.Errorf("turning allow-all on allowed %d requests, want 1", n)
			}
			awaitVerdict(t, b.link, "req-1=allow")
		})
	}
}

// A server started since knows no request: the card says whose it is, and goes
// on as the request's one card.
func TestACommandAskedAgainAfterARestartStaysAsked(t *testing.T) {
	ctx := context.Background()
	named := agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash", TaskID: monoflake.ID(taskA).String()}
	for name, ask := range map[string]func(*testing.T, *taskBoard){
		"a notification": func(t *testing.T, b *taskBoard) { relayThroughMiddleware(t, b.ps, middlewareRequest(b.ss, named)) },
		"a link": func(_ *testing.T, b *taskBoard) {
			b.ps.relayPermissionRequest(ctx, "sess-agent", named, clientIdentity{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newTaskBoard(t, allowingAll(agentTask(taskA, "ongoing")))
			b.task(taskA).Assignee = "human"
			ask(t, b)
			b.giveBack(taskA)

			b = newTaskBoard(t, *b.task(taskA))
			ask(t, b)
			if len(b.asked) != 0 {
				t.Errorf("a second card was posted on %v", b.asked)
			}
			if _, card := b.ps.cardPlace(callNamed(b.ps, "req-1")); card == 0 || card != b.task(taskA).Messages[0].ID {
				t.Errorf("the request goes on on card %d, want that of %+v", card, b.task(taskA).Messages)
			}
			b.ps.streamOpened(ctx, "sess-agent")
			b.wantStillWaiting(t)
		})
	}
}

// Only the command's own card, still waiting, from before the task was given back.
func TestWaitedForHuman(t *testing.T) {
	back := time.Now()
	const card = `{"type":"permission_request","requestId":"req-1","status":"pending"}`
	for name, tc := range map[string]struct {
		givenBack *time.Time
		at        time.Time
		raw       string
		want      bool
	}{
		"waited":        {&back, back.Add(-time.Second), card, true},
		"expired":       {&back, back.Add(-time.Second), strings.Replace(card, `"pending"`, `"cancelled","expired":true`, 1), true},
		"stopped":       {&back, back.Add(-time.Second), strings.Replace(card, "pending", "cancelled", 1), false},
		"asked since":   {&back, back.Add(time.Second), card, false},
		"never taken":   {nil, back.Add(-time.Second), card, false},
		"another's":     {&back, back.Add(-time.Second), strings.Replace(card, "req-1", "req-2", 1), false},
		"answered":      {&back, back.Add(-time.Second), strings.Replace(card, "pending", "allow", 1), false},
		"not a command": {&back, back.Add(-time.Second), strings.Replace(card, "permission_request", "elicitation", 1), false},
	} {
		task := entity.Task{GivenBackAt: tc.givenBack, Messages: []entity.Message{{}, {CreatedAt: tc.at, MetadataJSON: []byte(tc.raw)}}}
		if got := waitedForHuman(task, "req-1"); got != tc.want {
			t.Errorf("%s: waited for the human %v, want %v", name, got, tc.want)
		}
	}
}

// Each session's writes are for the task it is on, and it stays on it once it
// is done.
func TestAnAgentIsAtWorkOnItsOwnTask(t *testing.T) {
	b := newTaskBoard(t)
	other := namedSession(t, b.ps, "sess-two")
	b.ps.SetAgentSessions(&fakeSessions{})
	b.ps.takeUp(callOn(b.ss), entity.Task{ID: 1})
	b.ps.takeUp(callOn(other), entity.Task{ID: 2})
	for id, ss := range map[int64]*mcp.ServerSession{1: b.ss, 2: other} {
		at := attribution.AtOf(b.ps.atWork(t.Context(), callOn(ss)))
		if at.TaskID != id || at.WorkspaceID != b.ps.workspaceID {
			t.Errorf("at %+v, want task %d", at, id)
		}
		// So is what it makes through an add-on's tool.
		ctx, _ := b.ps.asAgent(t.Context(), callOn(ss))
		if got := attribution.AtOf(ctx); got != at {
			t.Errorf("an add-on is told of %+v, want %+v", got, at)
		}
	}
	if at := attribution.AtOf(b.ps.atWork(t.Context(), nil)); at != (attribution.At{WorkspaceID: b.ps.workspaceID}) {
		t.Errorf("with no session, at %+v", at)
	}
}

// Agents of one name share an id, so while another is attached a session's task
// alone says whose work it is.
func TestTheTaskOfAnAgentOfTheSameNameIsNotTaken(t *testing.T) {
	b := newTaskBoard(t)
	namedSession(t, b.ps, "sess-two")
	agents := &fakeSessions{}
	b.ps.SetAgentSessions(agents)
	id := agents.AgentID("claude-code")
	alike := func(attached int) {
		b.ps.streamingMu.Lock()
		defer b.ps.streamingMu.Unlock()
		b.ps.streaming = map[string]int{b.ss.ID(): 1, "sess-two": attached}
	}
	for _, tc := range []struct {
		what            string
		on              int64
		attached        int
		wantTask, agent int64
	}{
		{"on no task, another attached", 0, 1, 0, id},
		{"on a task, alone", 1, 0, 1, id},
		{"on a task, another attached", 1, 1, 1, 0},
	} {
		if alike(tc.attached); tc.on != 0 {
			b.ps.takeUp(callOn(b.ss), entity.Task{ID: tc.on})
		}
		if at := attribution.AtOf(b.ps.atWork(t.Context(), callOn(b.ss))); at.TaskID != tc.wantTask || at.AgentID != tc.agent {
			t.Errorf("%s: at %+v, want task %d of agent %d", tc.what, at, tc.wantTask, tc.agent)
		}
	}
}
