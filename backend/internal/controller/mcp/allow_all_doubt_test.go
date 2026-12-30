// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
)

const (
	taskC  = int64(77)
	claude = "claude-code"
)

// pushable is boardBesideCodex whose tasks can be pushed to the agent.
func pushable(t *testing.T, tasks ...entity.Task) *taskBoard {
	t.Helper()
	b := boardBesideCodex(t, tasks...)
	tokens := mock_auth.NewMockTokenService(gomock.NewController(t))
	tokens.EXPECT().ValidateToken(gomock.Any()).Return(nil, errNotTheRealThing).AnyTimes()
	b.ps.tokenSvc = tokens
	return b
}

func (b *taskBoard) push(id int64) {
	b.ps.SendChannelNotification(context.Background(), id, "a message")
	if b.task(id).Status == "notstarted" && b.ps.givenTask("sess-agent") != id {
		panic("the task went to another session")
	}
}

// messaged is a person's message on a blocked task, which sets it ongoing.
func (b *taskBoard) messaged(id int64) {
	b.task(id).Status = "ongoing"
	b.push(id)
}

// unreadable has reads of one task fail.
func (b *taskBoard) unreadable(id int64) {
	read := b.ps.getTask
	b.ps.getTask = func(ctx context.Context, asked int64) (entity.Task, error) {
		if asked == id {
			return entity.Task{}, errNotTheRealThing
		}
		return read(ctx, asked)
	}
}

func (b *taskBoard) unlisted() {
	b.ps.listTasks = func(context.Context, ListTasksFilter) ([]entity.Task, error) { return nil, errNotTheRealThing }
}

func (b *taskBoard) expect(t *testing.T, on int64, unasked bool) {
	t.Helper()
	b.runCommand(t)
	if unasked {
		b.wantUnasked(t, on)
		return
	}
	b.wantAsked(t, on)
}

// The agent works on A when the person writes in B, which was blocked: it may
// be on either, so both must allow the command.
func TestAMessageInAnotherTaskWhileBothAllowAll(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*taskBoard)
		unasked bool
	}{
		{"both on", func(*taskBoard) {}, true},
		{"the other off", func(b *taskBoard) { b.task(taskB).AllowAllCommands = false }, false},
		{"its own off", func(b *taskBoard) { b.task(taskA).AllowAllCommands = false }, false},
		{"the other the human's", func(b *taskBoard) { b.task(taskB).Assignee = "human" }, false},
		{"the other not readable", func(b *taskBoard) { b.unlisted() }, false},
		{"the other taken from the agent", func(b *taskBoard) {
			b.ps.SetTaken(func(_ context.Context, id int64) (int64, string, error) {
				if id == taskB {
					return 1, "completed", nil
				}
				return 0, "", nil
			})
		}, false},
		{"whether the other was taken not readable", func(b *taskBoard) {
			b.ps.SetTaken(func(_ context.Context, id int64) (int64, string, error) {
				if id == taskB {
					return 0, "", errNotTheRealThing
				}
				return 0, "", nil
			})
		}, false},
		{"its own another agent's", func(b *taskBoard) { b.task(taskA).ChosenAgentID = agentID("codex") }, false},
		{"the account closed", func(b *taskBoard) { b.ps.accountClosed = func() bool { return true } }, false},
		{"a blocked and a not started one beside, off", func(b *taskBoard) {
			b.tasks = append(b.tasks, namedTask(taskC, "blocked", claude), agentTask(78, "notstarted"))
		}, true}, // on its own ongoing one, it is on neither
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), allowingAll(namedTask(taskB, "blocked", claude)))
			b.setStatus(t, taskA, "ongoing")
			b.messaged(taskB)
			tc.then(b)
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// The same once the agent answered in B: the request is shown there.
func TestAReplyInTheMessagedTask(t *testing.T) {
	for _, ownOn := range []bool{true, false} {
		a := allowingAll(namedTask(taskA, "notstarted", claude))
		b := pushable(t, a, allowingAll(namedTask(taskB, "blocked", claude)))
		b.setStatus(t, taskA, "ongoing")
		b.messaged(taskB)
		b.replyTo(t, taskB)
		b.task(taskA).AllowAllCommands = ownOn
		b.expect(t, taskB, ownOn)
	}
}

// The agent's last task is blocked, and it runs a command for the one it was
// given before it sets that ongoing. taken says whether it took the blocked one
// up on this server or before a restart.
func TestAGivenTaskBesideABlockedOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*testing.T, *taskBoard)
		on      int64
		unasked bool
	}{
		{"both on", nil, taskB, true},
		{"the blocked one off", func(_ *testing.T, b *taskBoard) { b.task(taskA).AllowAllCommands = false }, taskB, false},
		{"the given one off", func(_ *testing.T, b *taskBoard) { b.task(taskB).AllowAllCommands = false }, taskB, false},
		{"the blocked one the human's", func(_ *testing.T, b *taskBoard) { b.task(taskA).Assignee = "human" }, taskB, false},
		{"the given one the human's", func(_ *testing.T, b *taskBoard) { b.task(taskB).Assignee = "human" }, taskA, true},
		{"the given one another agent's", func(_ *testing.T, b *taskBoard) { b.task(taskB).ChosenAgentID = agentID("codex") }, taskA, true},
		{"the list not readable", func(_ *testing.T, b *taskBoard) {
			b.ps.getTaskRow = b.ps.getTask
			putOn(b.ps, "sess-agent", taskA)
			b.unlisted()
		}, taskB, false},
		{"another blocked one of its own, off", func(_ *testing.T, b *taskBoard) {
			b.tasks = append(b.tasks, namedTask(taskC, "blocked", claude))
		}, taskB, false},
		{"another agent's blocked one, off", func(_ *testing.T, b *taskBoard) {
			b.tasks = append(b.tasks, namedTask(taskC, "blocked", "codex"))
		}, taskB, true},
		{"the human's own, off", func(_ *testing.T, b *taskBoard) { b.tasks = append(b.tasks, humanTask(taskC, "blocked")) }, taskB, true},
		{"another ongoing one, off", func(_ *testing.T, b *taskBoard) {
			b.tasks = append(b.tasks, namedTask(taskC, "ongoing", claude))
			putOn(b.ps, "sess-agent", taskA)
		}, taskB, false},
		{"one that ended since", func(_ *testing.T, b *taskBoard) {
			ended := allowingAll(namedTask(taskC, "completed", claude))
			ended.UpdatedAt = time.Now().Add(time.Second)
			b.tasks = append(b.tasks, ended)
		}, taskB, false},
		{"one that ended before", func(_ *testing.T, b *taskBoard) {
			b.ps.startedAt = time.Now().Add(-time.Hour)
			ended := namedTask(taskC, "completed", claude)
			ended.UpdatedAt = time.Now().Add(-2 * time.Hour)
			b.tasks = append(b.tasks, ended)
		}, taskB, true},
	} {
		for name, taken := range map[string]bool{"": true, ", after a restart": false} {
			t.Run(tc.name+name, func(t *testing.T) {
				b := pushable(t, allowingAll(namedTask(taskA, "blocked", claude)), allowingAll(agentTask(taskB, "notstarted")))
				if taken {
					b.setStatus(t, taskA, "ongoing")
					b.setStatus(t, taskA, "blocked")
				}
				b.push(taskB)
				if tc.then != nil {
					tc.then(t, b)
				}
				b.expect(t, tc.on, tc.unasked)
			})
		}
	}
}

// Just after a restart the session took up nothing here, and nobody knows yet
// who else comes back: one open task that allows all is still no doubt.
func TestAllowAllRightAfterARestart(t *testing.T) {
	for name, tc := range map[string]struct {
		beside  []entity.Task
		then    func(*testing.T, *taskBoard)
		unasked bool
	}{
		"its one open task":           {nil, nil, true},
		"beside one that allows":      {[]entity.Task{allowingAll(namedTask(taskB, "blocked", claude))}, nil, true},
		"beside one that does not":    {[]entity.Task{namedTask(taskB, "blocked", claude)}, nil, false},
		"beside an ongoing one, on":   {[]entity.Task{allowingAll(namedTask(taskB, "ongoing", claude))}, nil, true},
		"beside another session":      {nil, func(t *testing.T, b *taskBoard) { b.secondClaude(t) }, false},
		"beside one naming no agent":  {[]entity.Task{agentTask(taskB, "ongoing")}, nil, false},
		"its account closed":          {nil, func(_ *testing.T, b *taskBoard) { b.ps.accountClosed = func() bool { return true } }, false},
		"beside a closed one of late": {[]entity.Task{{ID: taskB, Status: "completed", Assignee: "agent", AllowAllCommands: true, UpdatedAt: time.Now()}}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := boardBesideCodex(t, append([]entity.Task{allowingAll(namedTask(taskA, "ongoing", claude))}, tc.beside...)...)
			b.ps.startedAt = time.Now()
			if tc.then != nil {
				tc.then(t, b)
			}
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// Asked before its stream was back, it is answered once it is, grace or not.
func TestARequestThatWaitedForItsStreamAfterARestart(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)))
	b.ps.startedAt = time.Now()
	b.ps.streaming = map[string]int{}
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.ps.streaming["sess-agent"] = 1
	b.ps.streamOpened(context.Background(), "sess-agent")
	awaitVerdict(t, b.link, "req-1=allow")
}

// A command that waits for the doubt over B is answered only once B allows it
// too. That B ended, or that the agent says it is on A, tells nothing of which
// task the command was for.
func TestAWaitingRequestOnceTheOtherTaskChanges(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		then    func(*testing.T, *taskBoard)
		allowed bool
	}{
		{"its allow-all turned on", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).AllowAllCommands = true
			b.ps.AllowOutstandingRequests(ctx, taskB)
		}, true},
		{"closed", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).Status = "completed"
			b.ps.RecheckRequests(ctx, taskB)
		}, false},
		{"closed, then the stream back", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).Status = "completed"
			b.ps.streamOpened(ctx, "sess-agent")
		}, false},
		{"closed, then its own switched on again", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).Status = "completed"
			b.ps.AllowOutstandingRequests(ctx, taskA)
		}, false},
		{"gone", func(_ *testing.T, b *taskBoard) {
			b.tasks = b.tasks[:1]
			b.ps.RecheckRequests(ctx, taskB)
		}, false},
		{"its own set ongoing again", func(t *testing.T, b *taskBoard) {
			b.setStatus(t, taskA, "ongoing")
			b.ps.RecheckRequests(ctx, taskA)
		}, false},
		{"on, and closed", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).AllowAllCommands, b.task(taskB).Status = true, "completed"
			b.ps.AllowOutstandingRequests(ctx, taskB)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), namedTask(taskB, "blocked", claude))
			b.setStatus(t, taskA, "ongoing")
			b.messaged(taskB)
			b.runCommand(t)
			b.wantAsked(t, taskA)
			tc.then(t, b)
			if tc.allowed {
				awaitVerdict(t, b.link, "req-1=allow")
				return
			}
			b.wantStillWaiting(t)
		})
	}
}

// One of the tasks was the human's as the command was asked, and may be why they
// took it: given back, it answers nothing that waited, and only that.
func TestAWaitingRequestOnceTheOtherTaskIsGivenBack(t *testing.T) {
	ctx := context.Background()
	b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), allowingAll(namedTask(taskB, "blocked", claude)))
	b.setStatus(t, taskA, "ongoing")
	b.messaged(taskB)
	b.task(taskB).Assignee = "human"
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.giveBack(taskB)
	b.ps.RecheckRequests(ctx, taskB)
	b.wantStillWaiting(t)

	a, other := *b.task(taskA), *b.task(taskB)
	for _, tc := range []struct {
		name, request string
		spoil         func()
		want          bool
	}{
		{"a new command", "req-2", func() {}, true},
		{"the one that waited", "req-1", func() {}, false},
		{"its card on the other", "req-1", func() {
			b.task(taskB).Messages, a.Messages = b.task(taskA).Messages, nil
		}, false},
		{"the other not readable", "req-2", func() { b.unreadable(taskB) }, false},
	} {
		tc.spoil()
		if got := b.ps.wouldAllow(ctx, "sess-agent", tc.request, a, other); got != tc.want {
			t.Errorf("%s: allowed %v, want %v", tc.name, got, tc.want)
		}
		a = *b.task(taskA)
	}
}

// A request asked while a task could not be read is the person's, whatever is
// read later.
func TestAWaitingRequestAskedWhenATaskCouldNotBeRead(t *testing.T) {
	ctx := context.Background()
	b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), allowingAll(namedTask(taskB, "blocked", claude)))
	b.setStatus(t, taskA, "ongoing")
	b.messaged(taskB)
	list := b.ps.listTasks
	b.unlisted()
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.ps.listTasks = list
	b.ps.RecheckRequests(ctx, taskA)
	b.ps.streamOpened(ctx, "sess-agent")
	b.wantStillWaiting(t)
}

// What a session took up and lost since it took up the one it is on may still
// run a command: closed after, handed on, gone or not readable.
func TestWhatEndedSinceIsStillInDoubt(t *testing.T) {
	later := func() time.Time { return time.Now().Add(time.Second) }
	for _, tc := range []struct {
		name    string
		then    func(*taskBoard)
		unasked bool
	}{
		{"still blocked, and on", func(*taskBoard) {}, true},
		{"closed since", func(b *taskBoard) { b.task(taskC).Status, b.task(taskC).UpdatedAt = "completed", later() }, false},
		{"closed before", func(b *taskBoard) { b.task(taskC).Status = "completed" }, true},
		{"handed on since", func(b *taskBoard) {
			b.task(taskC).ChosenAgentID, b.task(taskC).UpdatedAt = agentID("codex"), later()
		}, false},
		{"handed on before", func(b *taskBoard) { b.task(taskC).ChosenAgentID = agentID("codex") }, true},
		{"gone", func(b *taskBoard) { b.tasks = b.tasks[:1] }, false},
		{"not readable", func(b *taskBoard) { b.unreadable(taskC) }, false},
		{"closed ones not readable", func(b *taskBoard) {
			list := b.ps.listTasks
			b.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
				if f.Status[0] == "completed" {
					return nil, errNotTheRealThing
				}
				return list(ctx, f)
			}
		}, false},
		{"a list of closed ones that may be cut", func(b *taskBoard) {
			for i := range maybeOnLimit {
				b.tasks = append(b.tasks, entity.Task{ID: int64(1000 + i), Status: "completed", Assignee: "human", UpdatedAt: later()})
			}
		}, false},
		{"a list of closed ones, its last from before", func(b *taskBoard) {
			for i := range maybeOnLimit {
				b.tasks = append(b.tasks, entity.Task{ID: int64(1000 + i), Status: "completed", Assignee: "human"})
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), allowingAll(agentTask(taskC, "notstarted")))
			b.setStatus(t, taskC, "ongoing")
			b.setStatus(t, taskC, "blocked")
			b.setStatus(t, taskA, "ongoing")
			b.setStatus(t, taskA, "blocked")
			tc.then(b)
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// The human's own ongoing task is no agent's, unless one was seen to take it up,
// or that may be forgotten.
func TestTheHumansOngoingTaskInDoubt(t *testing.T) {
	for name, tc := range map[string]struct {
		then    func(*testing.T, *taskBoard)
		unasked bool
	}{
		"their own":            {func(*testing.T, *taskBoard) {}, true},
		"set ongoing by a cli": {func(t *testing.T, b *taskBoard) { b.cliSets(t, taskC) }, false},
		"long ago":             {func(_ *testing.T, b *taskBoard) { b.ps.takenForgot = 1 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), humanTask(taskC, "ongoing"))
			b.setStatus(t, taskA, "ongoing")
			b.setStatus(t, taskA, "blocked")
			tc.then(t, b)
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// Where a request is shown: on the task the agent was given only while its own
// is parked, and while the given one still waits for it.
func TestWhereARequestIsShownOnceATaskIsGiven(t *testing.T) {
	for _, tc := range []struct {
		name string
		own  string
		then func(*testing.T, *taskBoard)
		want int64
	}{
		{"its own blocked", "blocked", nil, taskB},
		{"its own ongoing", "ongoing", nil, taskA},
		{"it replied in its own since", "blocked", func(t *testing.T, b *taskBoard) { b.replyTo(t, taskA) }, taskA},
		{"the given one closed since", "blocked", func(_ *testing.T, b *taskBoard) { b.task(taskB).Status = "completed" }, taskA},
		{"the given one gone", "blocked", func(_ *testing.T, b *taskBoard) { b.tasks = b.tasks[:1] }, taskA},
		{"its own not readable", "blocked", func(_ *testing.T, b *taskBoard) { b.unreadable(taskA) }, taskA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, agentTask(taskA, "notstarted"), agentTask(taskB, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			b.push(taskB)
			b.setStatus(t, taskA, tc.own)
			if tc.then != nil {
				tc.then(t, b)
			}
			if got := b.ps.givenInstead(context.Background(), "sess-agent", agentlink.PermissionRequest{}, taskA); got != tc.want {
				t.Errorf("shown on %d, want %d", got, tc.want)
			}
		})
	}
}

// With no task open at all, a command for the one just given is asked, or
// allowed, on that one: before, it was refused and nobody was asked.
func TestACommandForTheFirstTaskGiven(t *testing.T) {
	for _, on := range []bool{true, false} {
		task := agentTask(taskB, "notstarted")
		task.AllowAllCommands = on
		b := pushable(t, task)
		b.push(taskB)
		b.expect(t, taskB, on)
	}
}

// A read of the next task by a caller with no session gives it to nobody.
func TestATaskGivenToNoSession(t *testing.T) {
	b := newTaskBoard(t)
	b.ps.noteGiven("", taskB)
	if len(b.ps.sessionGiven) != 0 {
		t.Errorf("given %v, want none", b.ps.sessionGiven)
	}
}

// The manager looks again only on a server it runs.
func TestTheManagerRechecksRequests(t *testing.T) {
	ctx := context.Background()
	b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), namedTask(taskB, "blocked", claude))
	b.setStatus(t, taskA, "ongoing")
	b.messaged(taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.task(taskB).AllowAllCommands = true
	m := &Manager{servers: map[int64]*WorkspaceServer{1: b.ps}}
	m.RecheckRequests(ctx, 2, taskB)
	b.wantStillWaiting(t)
	m.RecheckRequests(ctx, 1, taskB)
	awaitVerdict(t, b.link, "req-1=allow")
}

// movedAway is a task moved to another workspace: not found here, and taken.
func (b *taskBoard) movedAway(id int64) {
	b.tasks = slices.DeleteFunc(b.tasks, func(t entity.Task) bool { return t.ID == id })
	b.ps.SetTaken(func(_ context.Context, asked int64) (int64, string, error) {
		if asked == id {
			return 1, taskMovedAway, nil
		}
		return 0, "", nil
	})
}

// What a session on a moved task asks is that task's, and refused: never put on
// the one it was given, whose setting would allow it.
func TestAGivenTaskNeverAnswersForAMovedOne(t *testing.T) {
	b := pushable(t, allowingAll(agentTask(taskB, "notstarted")), namedTask(taskA, "blocked", claude))
	b.replyTo(t, taskA)
	b.push(taskB)
	b.movedAway(taskA)
	if got := b.ps.requestTask(context.Background(), "sess-agent", agentlink.PermissionRequest{ToolName: "Bash"}); got != taskA {
		t.Errorf("asked on %d, want %d, where it is refused", got, taskA)
	}
	b.runCommand(t)
	awaitVerdict(t, b.link, "req-1=deny")
}

// A hand-off puts its task back to not started, for the next agent: what the one
// that left it still runs is not for its other task's setting.
func TestATaskHandedOnIsStillInDoubt(t *testing.T) {
	for _, status := range []string{"notstarted", "ongoing", "completed"} {
		b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskC, "notstarted"))
		for _, id := range []int64{taskC, taskA} {
			b.setStatus(t, id, "ongoing")
			b.setStatus(t, id, "blocked")
		}
		c := b.task(taskC)
		c.Status, c.ChosenAgentID, c.UpdatedAt = status, agentID("codex"), time.Now().Add(time.Second)
		b.expect(t, taskA, false)
	}
}

// Shown on a task it replied in, and holding another: it turns from one to the
// next, so any it has open may be the one.
func TestARequestShownOnAnotherThanTheOneHeld(t *testing.T) {
	for _, on := range []bool{true, false} {
		d := namedTask(78, "blocked", claude)
		d.AllowAllCommands = on
		b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), d, allowingAll(namedTask(taskC, "blocked", claude)))
		b.setStatus(t, taskA, "ongoing")
		b.replyTo(t, 78)
		b.replyTo(t, taskC)
		b.expect(t, taskC, on)
	}
}

// A server started since knows of the doubt from the card.
func TestADoubtOutlivesARestart(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*taskBoard)
		allowed bool
	}{
		{"the other closed long ago", func(b *taskBoard) { b.task(taskB).Status = "completed" }, false},
		{"the other on by now", func(b *taskBoard) { b.task(taskB).AllowAllCommands = true }, true},
		{"a card that says nothing of it", func(b *taskBoard) {
			b.task(taskB).AllowAllCommands = true
			raw := b.task(taskA).Messages[0].MetadataJSON
			b.task(taskA).Messages[0].MetadataJSON = []byte(strings.Replace(string(raw), "mayBeFor", "other", 1))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), namedTask(taskB, "blocked", claude))
			b.setStatus(t, taskA, "ongoing")
			b.messaged(taskB)
			b.runCommand(t)
			b.wantAsked(t, taskA)
			b.task(taskB).UpdatedAt = time.Now().Add(-2 * time.Hour)
			tc.then(b)

			b = boardBesideCodex(t, b.tasks...)
			b.ps.startedAt = time.Now().Add(-time.Hour)
			b.runCommand(t)
			if tc.allowed {
				awaitVerdict(t, b.link, "req-1=allow")
				return
			}
			b.wantStillWaiting(t)
			// Turned on for the other, it is looked at again on this server too.
			b.task(taskB).Status, b.task(taskB).AllowAllCommands = "ongoing", true
			b.ps.AllowOutstandingRequests(context.Background(), taskB)
			if tc.name == "the other closed long ago" {
				awaitVerdict(t, b.link, "req-1=allow")
			}
		})
	}
}

// The other task closes just as the person is asked: the doubt is the one from
// before.
func TestTheOtherTaskClosesAsTheQuestionIsAsked(t *testing.T) {
	b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), namedTask(taskB, "blocked", claude))
	b.setStatus(t, taskA, "ongoing")
	b.messaged(taskB)
	list, reads := b.ps.listTasks, 0
	b.ps.listTasks = func(ctx context.Context, f ListTasksFilter) ([]entity.Task, error) {
		tasks, err := list(ctx, f)
		if reads++; reads == 2 {
			b.task(taskB).Status = "completed"
		}
		return tasks, err
	}
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.wantStillWaiting(t)
}

// Asked while its stream was down, its agent is not known: the doubt is over
// every task that some agent may be on, and only its own count once it is.
func TestADoubtFromBeforeTheStreamWasBack(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		other   entity.Task
		allowed bool
	}{
		{"its own, closed since", namedTask(taskB, "blocked", claude), false},
		{"another agent's, closed since", namedTask(taskB, "blocked", "codex"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), tc.other)
			b.setStatus(t, taskA, "ongoing")
			b.messaged(taskB)
			b.ps.streaming = map[string]int{}
			b.runCommand(t)
			b.wantAsked(t, taskA)
			b.task(taskB).Status = "completed"
			b.ps.streaming["sess-agent"] = 1
			b.ps.streamOpened(ctx, "sess-agent")
			if tc.allowed {
				awaitVerdict(t, b.link, "req-1=allow")
				return
			}
			b.wantStillWaiting(t)
		})
	}
}

// A task given before the session took another up is not what it turns to.
func TestATaskTakenUpSinceOneWasGiven(t *testing.T) {
	b := pushable(t, agentTask(taskB, "notstarted"), agentTask(taskA, "notstarted"))
	b.getNext(t)
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskA, "blocked")
	b.expect(t, taskA, false)
}

// Asked again, a request stays on the card it has.
func TestARequestAskedAgainOnceATaskIsGiven(t *testing.T) {
	b := pushable(t, namedTask(taskA, "blocked", claude), namedTask(taskB, "notstarted", claude))
	b.replyTo(t, taskA)
	b.runCommand(t)
	b.push(taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
}

// parked is a board whose session took C (allow-all off) up and then A
// (allow-all on), both blocked by now.
func parked(t *testing.T) *taskBoard {
	t.Helper()
	b := pushable(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskC, "notstarted"))
	for _, id := range []int64{taskC, taskA} {
		b.setStatus(t, id, "ongoing")
		b.setStatus(t, id, "blocked")
	}
	return b
}

// handOn gives a task to codex, as a hand-off does.
func (b *taskBoard) handOn(id int64) {
	on := b.task(id)
	on.Status, on.ChosenAgentID, on.UpdatedAt = "notstarted", agentID("codex"), time.Now()
}

// The next agent that takes a task up does not end the doubt of the first.
func TestATaskHandedOnAndTakenUp(t *testing.T) {
	b := parked(t)
	b.handOn(taskC)
	b.secondClaude(t)
	b.ps.takeUp(callOn(b.session(t, "sess-two")), *b.task(taskC))
	b.task(taskC).Status = "ongoing"
	delete(b.ps.streaming, "sess-two")
	b.expect(t, taskA, false)
}

// Nor does its name on the task, for a command asked while the stream was down.
func TestATaskHandedOnWhileTheStreamWasDown(t *testing.T) {
	b := parked(t)
	b.handOn(taskC)
	b.ps.streaming = map[string]int{}
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.ps.streaming["sess-agent"] = 1
	b.setStatus(t, taskA, "ongoing")
	b.ps.streamOpened(context.Background(), "sess-agent")
	b.wantStillWaiting(t)
}

// A session back on its earlier task may still run a command for the later one:
// that one has a say until the session sets a task ongoing again.
func TestALaterTaskThatEndedHasASay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*testing.T, *taskBoard)
		unasked bool
	}{
		{"off", func(*testing.T, *taskBoard) {}, false},
		{"on", func(_ *testing.T, b *taskBoard) { b.task(taskC).AllowAllCommands = true }, true},
		{"on, and closed by the person", func(_ *testing.T, b *taskBoard) {
			b.task(taskC).AllowAllCommands = true
			b.ps.SetTaken(func(_ context.Context, id int64) (int64, string, error) {
				if id == taskC {
					return 1, "completed", nil
				}
				return 0, "", nil
			})
		}, false},
		{"on, and gone", func(_ *testing.T, b *taskBoard) { b.tasks = b.tasks[:1] }, false},
		{"off, its own set ongoing again", func(t *testing.T, b *taskBoard) { b.setStatus(t, taskA, "ongoing") }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskC, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			b.setStatus(t, taskC, "ongoing")
			b.setStatus(t, taskC, "completed")
			tc.then(t, b)
			b.ps.sessionTasksMu.Lock()
			b.ps.sessionTasks["sess-agent"] = taskA
			b.ps.sessionTasksMu.Unlock()
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// A reply in the messaged task while another agent task, never this session's,
// was closed: nothing of that one is in doubt.
func TestAReplyInTheMessagedTaskBesideAClosedOne(t *testing.T) {
	closed := allowingAll(namedTask(taskC, "completed", claude))
	closed.UpdatedAt = time.Now().Add(time.Minute)
	b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), allowingAll(namedTask(taskB, "blocked", claude)), closed)
	b.setStatus(t, taskA, "ongoing")
	b.messaged(taskB)
	b.replyTo(t, taskB)
	b.expect(t, taskB, true)
}

// A given task handed on since is no place for a request, nor while the
// session's agent is not known.
func TestAGivenTaskHandedOn(t *testing.T) {
	b := pushable(t, allowingAll(agentTask(taskA, "notstarted")), agentTask(taskB, "notstarted"))
	b.setStatus(t, taskA, "ongoing")
	b.setStatus(t, taskA, "blocked")
	b.push(taskB)
	b.handOn(taskB)
	b.ps.streaming = map[string]int{}
	b.expect(t, taskA, false)
}

// Asked again after a restart, a request stays on its card, whatever was given
// meanwhile.
func TestACardStaysItsRequestsAfterARestart(t *testing.T) {
	b := pushable(t, allowingAll(namedTask(taskA, "blocked", claude)), namedTask(taskC, "blocked", claude))
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.task(taskC).Status, b.task(taskC).UpdatedAt = "completed", time.Now().Add(-2*time.Hour)

	b = pushable(t, append(b.tasks, allowingAll(namedTask(taskB, "notstarted", claude)))...)
	b.ps.startedAt = time.Now().Add(-time.Hour)
	b.push(taskB)
	b.runCommand(t)
	if len(b.asked) != 0 {
		t.Errorf("a second card was posted on %v", b.asked)
	}
	b.wantStillWaiting(t)
}

// The card says it also for a request asked while the agent was not known.
func TestADoubtOnTheCardOfAnUnknownAgent(t *testing.T) {
	for other, allowed := range map[string]bool{claude: false, "codex": true} {
		b := pushable(t, allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskB, "ongoing", other))
		b.ps.startedAt = time.Now().Add(-time.Hour)
		b.ps.streaming = map[string]int{}
		b.runCommand(t)
		b.wantAsked(t, taskA)
		b.task(taskB).Status, b.task(taskB).UpdatedAt = "completed", time.Now().Add(-2*time.Hour)

		b = boardBesideCodex(t, b.tasks...)
		b.ps.startedAt = time.Now().Add(-time.Hour)
		b.runCommand(t)
		if allowed {
			awaitVerdict(t, b.link, "req-1=allow")
			continue
		}
		b.wantStillWaiting(t)
	}
}

// What a session lost is bounded; one forgotten counts as unreadable from then.
func TestTheTasksASessionLostAreBounded(t *testing.T) {
	b := newTaskBoard(t)
	other := callOn(namedSession(t, b.ps, "sess-two"))
	for i := range lostKept + 2 {
		task := entity.Task{ID: int64(1000 + i)}
		b.ps.takeUp(callOn(b.ss), task)
		b.ps.takeUp(other, task)
	}
	lost := b.ps.lostBySession("sess-agent")
	if len(lost) != lostKept || lost[0].id != 0 || lost[1].id != 1003 {
		t.Errorf("kept %d, the first %+v, want %d with an unknown one first", len(lost), lost[:2], lostKept)
	}
}

// A card that is not among the messages read says nothing: the person answers.
func TestADoubtWhoseCardIsNotFound(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)))
	call := &permissionCall{p: agentlink.PermissionRequest{RequestID: "req-1", ToolName: "Bash"}, session: "sess-agent", taskID: taskA, cardID: 999}
	b.ps.noteMayBeFor(context.Background(), call, *b.task(taskA))
	if may := b.ps.mayBeFor(call); len(may) != 1 || may[0].id != 0 {
		t.Errorf("noted %+v, want one unknown", may)
	}
	if b.ps.allowsAllCall(context.Background(), call, *b.task(taskA)) {
		t.Error("allowed, want the person asked")
	}
}

// Asked on the task it was given, a request stays there when it is asked again
// once the session's own is ongoing again.
func TestARequestAskedAgainOnceItsOwnTaskGoesOn(t *testing.T) {
	b := pushable(t, namedTask(taskA, "blocked", claude), namedTask(taskB, "notstarted", claude))
	b.replyTo(t, taskA)
	b.push(taskB)
	b.runCommand(t)
	b.wantAsked(t, taskB)
	b.task(taskA).Status = "ongoing"
	b.runCommand(t)
	b.wantAsked(t, taskB)
}

// Of the tasks another session took over only those since count, and one that
// cannot be read leaves all of it unknown.
func TestEndedSinceCountsWhatWasTakenOver(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	b := boardBesideCodex(t, agentTask(taskA, "ongoing"), agentTask(taskC, "ongoing"))
	b.ps.sessionLost = map[string][]lostTask{"sess-agent": {{id: taskA, at: now.Add(-time.Hour)}, {id: taskC, at: now}}}
	ended, read := b.ps.endedSince(ctx, "sess-agent", now.Add(-time.Minute), true)
	if !read || len(ended) != 1 || ended[0].ID != taskC {
		t.Errorf("ended %+v, read %v; want task %d alone", ended, read, taskC)
	}
	b.unreadable(taskC)
	if _, read = b.ps.endedSince(ctx, "sess-agent", now.Add(-time.Minute), true); read {
		t.Error("read, want it unknown")
	}
}
