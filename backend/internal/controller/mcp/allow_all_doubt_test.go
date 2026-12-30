// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"slices"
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
	if b.task(id).Status == "notstarted" && b.ps.givenTask("sess-agent").id != id {
		panic("the task went to another session")
	}
}

// messaged is a person's message on a blocked task, which sets it ongoing.
func (b *taskBoard) messaged(id int64) {
	b.task(id).Status, b.task(id).UpdatedAt, b.started[id] = "ongoing", time.Now(), time.Now()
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
	b.ps.tasksInHand = func(context.Context, []int64, time.Time, time.Time) ([]entity.TaskInHand, error) {
		return nil, errNotTheRealThing
	}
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

// How long ago a task changed, as each case below is tried.
const (
	recent = leftoverFor - time.Minute
	old    = leftoverFor + time.Minute
)

// Every state another task may be in beside the one a command is shown on, which
// allows all: whether that other one, with allow-all off, has the person asked,
// once it changed lately and once it did longer ago. With allow-all on none does.
func TestWhichTasksHaveASay(t *testing.T) {
	const other, elsewhere = "codex", int64(200)
	in := func(status, agent, assignee string) entity.Task {
		task := namedTask(taskC, status, agent)
		task.Assignee = assignee
		return task
	}
	moved := func(task entity.Task) entity.Task {
		task.WorkspaceID = elsewhere
		return task
	}
	for _, tc := range []struct {
		name         string
		other        entity.Task
		takenUp      bool
		parked       bool // the one the command is shown on is blocked, so nothing is ongoing
		lately, then bool // whether it has a say
	}{
		{"ongoing", in("ongoing", claude, "agent"), false, false, true, true},
		{"ongoing, naming none", in("ongoing", "", "agent"), false, false, true, true},
		{"ongoing, another agent's", in("ongoing", other, "agent"), false, false, false, false},
		{"ongoing, taken over by another agent", in("ongoing", other, "agent"), true, false, true, false},
		{"blocked", in("blocked", claude, "agent"), false, false, true, false},
		{"blocked, nothing ongoing", in("blocked", claude, "agent"), false, true, true, true},
		{"blocked, naming none, nothing ongoing", in("blocked", "", "agent"), false, true, true, true},
		{"blocked, another agent's, nothing ongoing", in("blocked", other, "agent"), false, true, false, false},
		{"completed", in("completed", claude, "agent"), false, false, true, false},
		{"rejected, nothing ongoing", in("rejected", "", "agent"), false, true, true, false},
		{"paused", in("paused", claude, "agent"), false, false, true, false},
		{"completed by another agent", in("completed", other, "agent"), false, false, false, false},
		{"completed, handed on before", in("completed", other, "agent"), true, false, true, false},
		{"scheduled", in("cron", claude, "agent"), false, true, false, false},
		{"not started", in("notstarted", claude, "agent"), false, false, false, false},
		{"not started, nothing ongoing", in("notstarted", claude, "agent"), false, true, true, true},
		{"not started, another agent's", in("notstarted", other, "agent"), false, true, false, false},
		{"handed on", in("notstarted", other, "agent"), true, false, true, false},
		{"put back to not started", in("notstarted", claude, "agent"), true, false, true, false},
		{"moved", moved(in("notstarted", claude, "agent")), true, false, true, false},
		{"moved, still blocked, nothing ongoing", moved(in("blocked", claude, "agent")), true, true, true, false},
		{"another workspace's", moved(in("ongoing", claude, "agent")), false, true, false, false},
	} {
		for _, age := range []time.Duration{0, recent, old, 100 * old} {
			for _, on := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s, %v ago, allow-all %v", tc.name, age, on), func(t *testing.T) {
					shown := allowingAll(namedTask(taskA, "ongoing", claude))
					if tc.parked {
						shown.Status = "blocked"
					}
					task := tc.other
					task.AllowAllCommands, task.UpdatedAt = on, time.Now().Add(-age)
					b := boardBesideCodex(t, shown, task)
					putOn(b.ps, "sess-agent", taskA)
					b.takenUp[taskC] = tc.takenUp
					says := tc.then
					if age < leftoverFor {
						says = tc.lately
					}
					b.expect(t, taskA, on || !says)
				})
			}
		}
	}
}

// One of the human's has a say, whatever its setting, once an agent took it up.
func TestATaskOfTheHumansHasASay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  string
		agent   string
		takenUp bool
		age     time.Duration
		unasked bool
	}{
		{"their own", "ongoing", "", false, 0, true},
		{"their own, not started", "notstarted", claude, false, 0, true},
		{"taken over", "ongoing", claude, true, old, false},
		{"taken over, naming none", "ongoing", "", true, old, false},
		{"taken over and closed", "completed", claude, true, recent, false},
		{"taken over and closed before", "completed", claude, true, old, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theirs := allowingAll(namedTask(taskC, tc.status, tc.agent))
			theirs.Assignee, theirs.UpdatedAt = "human", time.Now().Add(-tc.age)
			b := boardBesideCodex(t, allowingAll(namedTask(taskA, "blocked", claude)), theirs)
			putOn(b.ps, "sess-agent", taskA)
			b.takenUp[taskC] = tc.takenUp
			b.expect(t, taskA, tc.unasked)
		})
	}
}

// The agent works on A when the person writes in B, which was blocked: it may
// be on either, so both must allow the command.
func TestAMessageInAnotherTaskWhileBothAllowAll(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*testing.T, *taskBoard)
		on      int64
		unasked bool
	}{
		{"both on", func(*testing.T, *taskBoard) {}, taskA, true},
		{"both on, once it replied there", func(t *testing.T, b *taskBoard) { b.replyTo(t, taskB) }, taskB, true},
		{"the other off", func(_ *testing.T, b *taskBoard) { b.task(taskB).AllowAllCommands = false }, taskA, false},
		{"its own off", func(_ *testing.T, b *taskBoard) { b.task(taskA).AllowAllCommands = false }, taskA, false},
		{"its own off, once it replied there", func(t *testing.T, b *taskBoard) {
			b.replyTo(t, taskB)
			b.task(taskA).AllowAllCommands = false
		}, taskB, false},
		{"the other the human's", func(_ *testing.T, b *taskBoard) { b.task(taskB).Assignee = "human" }, taskA, false},
		{"not readable", func(_ *testing.T, b *taskBoard) { b.unlisted() }, taskA, false},
		{"no read of them", func(_ *testing.T, b *taskBoard) { b.ps.SetTasksInHand(nil) }, taskA, false},
		{"its own another agent's", func(_ *testing.T, b *taskBoard) { b.task(taskA).ChosenAgentID = agentID("codex") }, taskA, false},
		{"the account closed", func(_ *testing.T, b *taskBoard) { b.ps.accountClosed = func() bool { return true } }, taskA, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "notstarted", claude)), allowingAll(namedTask(taskB, "blocked", claude)))
			b.setStatus(t, taskA, "ongoing")
			b.messaged(taskB)
			tc.then(t, b)
			b.expect(t, tc.on, tc.unasked)
		})
	}
}

// The agent's last task is blocked, and it runs a command for the one it was
// given before it sets that ongoing. before says whether it took the blocked one
// up on this server or before a restart.
func TestAGivenTaskBesideABlockedOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		then    func(*taskBoard)
		on      int64
		unasked bool
	}{
		{"both on", func(*taskBoard) {}, taskB, true},
		{"the blocked one off", func(b *taskBoard) { b.task(taskA).AllowAllCommands = false }, taskB, false},
		{"the given one off", func(b *taskBoard) { b.task(taskB).AllowAllCommands = false }, taskB, false},
		{"the blocked one the human's", func(b *taskBoard) { b.task(taskA).Assignee = "human" }, taskB, false},
		{"another not started, off", func(b *taskBoard) { b.tasks = append(b.tasks, agentTask(taskC, "notstarted")) }, taskB, true},
		{"the given one handed on, off", func(b *taskBoard) {
			*b.task(taskB) = namedTask(taskB, "notstarted", "codex")
			b.task(taskB).UpdatedAt = time.Now()
		}, taskA, false},
		{"the given one gone", func(b *taskBoard) { b.tasks = b.tasks[:1] }, taskA, false},
	} {
		for name, before := range map[string]bool{"": false, ", after a restart": true} {
			t.Run(tc.name+name, func(t *testing.T) {
				b := pushable(t, allowingAll(namedTask(taskA, "blocked", claude)), allowingAll(agentTask(taskB, "notstarted")))
				if !before {
					b.setStatus(t, taskA, "ongoing")
					b.setStatus(t, taskA, "blocked")
				}
				b.push(taskB)
				tc.then(b)
				b.expect(t, tc.on, tc.unasked)
			})
		}
	}
}

// Beside an ongoing task, one given has a say only for a while.
func TestATaskGivenBesideAnOngoingOne(t *testing.T) {
	for age, unasked := range map[time.Duration]bool{0: false, recent: false, old: true} {
		b := pushable(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"))
		putOn(b.ps, "sess-agent", taskA)
		b.ps.sessionGiven = map[string]givenTask{"sess-agent": {id: taskB, at: time.Now().Add(-age)}}
		b.expect(t, taskA, unasked)
	}
}

// Just after a restart the session took up nothing here: one open task that
// allows all is no doubt, beside another session or not.
func TestAllowAllRightAfterARestart(t *testing.T) {
	for _, second := range []bool{false, true} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)))
		if second {
			b.secondClaude(t)
		}
		b.expect(t, taskA, true)
	}
}

// Asked before its stream was back, a command is answered once it is, unless
// another task has a say in it by then.
func TestARequestThatWaitedForItsStream(t *testing.T) {
	for _, beside := range []bool{false, true} {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)))
		if beside {
			b.tasks = append(b.tasks, namedTask(taskC, "ongoing", claude))
		}
		b.ps.streaming = map[string]int{}
		b.runCommand(t)
		b.wantAsked(t, taskA)
		if beside { // handed on and taken up while the connection was down
			b.takenUp[taskC] = true
			b.task(taskC).ChosenAgentID, b.task(taskC).UpdatedAt = agentID("codex"), time.Now()
		}
		b.ps.streaming["sess-agent"] = 1
		b.ps.streamOpened(context.Background(), "sess-agent")
		if beside {
			b.wantStillWaiting(t)
			continue
		}
		awaitVerdict(t, b.link, "req-1=allow")
	}
}

// A command that waits for B is answered once B allows it too, not because B
// ended, changed hands or is gone.
func TestAWaitingRequestOnceTheOtherTaskChanges(t *testing.T) {
	ctx := context.Background()
	changed := func(b *taskBoard, id int64, to entity.Task) {
		b.takenUp[id] = true
		to.UpdatedAt = time.Now()
		*b.task(id) = to
		b.ps.RecheckRequests(ctx)
	}
	for _, tc := range []struct {
		name    string
		then    func(*testing.T, *taskBoard)
		allowed bool
	}{
		{"its allow-all turned on", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).AllowAllCommands = true
			b.ps.AllowOutstandingRequests(ctx, taskB)
		}, true},
		{"on, and closed", func(_ *testing.T, b *taskBoard) {
			changed(b, taskB, allowingAll(namedTask(taskB, "completed", claude)))
		}, true},
		{"closed", func(_ *testing.T, b *taskBoard) { changed(b, taskB, namedTask(taskB, "completed", claude)) }, false},
		{"handed on", func(_ *testing.T, b *taskBoard) { changed(b, taskB, namedTask(taskB, "notstarted", "codex")) }, false},
		{"blocked again", func(_ *testing.T, b *taskBoard) { changed(b, taskB, namedTask(taskB, "blocked", claude)) }, false},
		{"closed, then its own switched on again", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).Status, b.task(taskB).UpdatedAt = "completed", time.Now()
			b.ps.AllowOutstandingRequests(ctx, taskA)
		}, false},
		{"its own set ongoing again", func(t *testing.T, b *taskBoard) {
			b.setStatus(t, taskA, "ongoing")
			b.ps.RecheckRequests(ctx)
		}, false},
		{"on, given back since it was asked", func(_ *testing.T, b *taskBoard) {
			b.task(taskB).AllowAllCommands = true
			b.giveBack(taskB)
			b.ps.RecheckRequests(ctx)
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

// What a command that waits is for is judged as of when it was asked: a task
// started since does not end the doubt over a blocked one.
func TestAWaitingRequestOnceItsTaskIsStarted(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "blocked", claude)), namedTask(taskC, "blocked", claude))
	b.runCommand(t)
	b.wantAsked(t, taskA)
	b.setStatus(t, taskA, "ongoing")
	b.ps.RecheckRequests(context.Background())
	b.wantStillWaiting(t)
}

// A server started since goes by when the card was posted.
func TestADoubtOutlivesARestart(t *testing.T) {
	const asked = 3 * time.Hour
	for name, tc := range map[string]struct {
		closed  time.Duration // how long before it was asked
		allowed bool
	}{"closed just before": {recent, false}, "closed after": {-time.Hour, false}, "closed long before": {old, true}} {
		t.Run(name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskC, "ongoing", claude))
			b.runCommand(t)
			b.wantAsked(t, taskA)
			b.task(taskA).Messages[0].CreatedAt = time.Now().Add(-asked)
			b.task(taskC).Status, b.task(taskC).UpdatedAt = "completed", time.Now().Add(-asked-tc.closed)

			b = boardBesideCodex(t, b.tasks...)
			b.runCommand(t)
			if len(b.asked) != 0 {
				t.Errorf("a second card was posted on %v", b.asked)
			}
			if tc.allowed {
				awaitVerdict(t, b.link, "req-1=allow")
				return
			}
			b.wantStillWaiting(t)
		})
	}
}

// The agent may be named by any of the names it goes by, and 0 names nobody.
func TestAgentIDs(t *testing.T) {
	b := boardBesideCodex(t)
	for _, tc := range []struct {
		agent agentlink.ClientInfo
		want  []int64
	}{
		{agentlink.ClientInfo{Name: "Codex CLI", Agent: "codex"}, []int64{agentID("Codex CLI"), agentID("codex")}},
		{agentlink.ClientInfo{Name: claude}, []int64{agentID(claude)}},
	} {
		if got := b.ps.agentIDs(&tc.agent); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.agent, got, tc.want)
		}
	}
}

// Its own task that is gone, or cannot be read, leaves unknown what a command is
// for.
func TestACommandOnceItsOwnTaskIsGone(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)))
	putOn(b.ps, "sess-agent", taskC)
	b.expect(t, taskA, false)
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
	m.RecheckRequests(ctx, 2)
	b.wantStillWaiting(t)
	m.RecheckRequests(ctx, 1)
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

// Asked again, a request stays on the card it has.
func TestARequestAskedAgainOnceATaskIsGiven(t *testing.T) {
	b := pushable(t, namedTask(taskA, "blocked", claude), namedTask(taskB, "notstarted", claude))
	b.replyTo(t, taskA)
	b.runCommand(t)
	b.push(taskB)
	b.runCommand(t)
	b.wantAsked(t, taskA)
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
