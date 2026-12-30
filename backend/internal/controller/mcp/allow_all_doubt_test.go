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
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_auth "github.com/agentrq/agentrq/backend/internal/service/mocks/auth"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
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
	if given := b.ps.hands().given; b.task(id).Status == "notstarted" && (len(given) == 0 || given[len(given)-1].id != id) {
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
		{"the given one off, and gone", func(b *taskBoard) {
			b.task(taskB).AllowAllCommands = false
			b.going(taskB)
		}, taskA, false},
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
		b.ps.handNotes.given = []givenTask{{id: taskB, sessID: "sess-agent", at: time.Now().Add(-age)}}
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

// going has a task deleted, or moved away, as the controller does.
func (b *taskBoard) going(id int64) {
	b.ps.TaskGoing(*b.task(id))
	b.tasks = slices.DeleteFunc(b.tasks, func(t entity.Task) bool { return t.ID == id })
}

// A question that waits because of a task stays with the person once that one is
// deleted or moved away, for good, and new ones do for a while.
func TestATaskThatIsGoneHasASay(t *testing.T) {
	human := func(task entity.Task) entity.Task {
		task.Assignee = "human"
		return task
	}
	closed := func(task entity.Task, ago time.Duration) entity.Task {
		task.UpdatedAt = time.Now().Add(-ago)
		return task
	}
	for _, tc := range []struct {
		name    string
		gone    entity.Task
		ago     time.Duration // since it went
		unasked bool
	}{
		{"off", namedTask(taskB, "ongoing", claude), 0, false},
		{"off, a while ago", namedTask(taskB, "ongoing", claude), recent, false},
		{"off, longer ago", namedTask(taskB, "ongoing", claude), old, true},
		{"on", allowingAll(namedTask(taskB, "ongoing", claude)), 0, true},
		{"on, taken over by the human", allowingAll(human(namedTask(taskB, "ongoing", claude))), 0, false},
		{"the human's own", human(agentTask(taskB, "notstarted")), 0, true},
		{"a schedule", agentTask(taskB, "cron"), 0, true},
		{"off, closed lately", closed(agentTask(taskB, "completed"), recent), 0, false},
		{"off, closed before", closed(agentTask(taskB, "completed"), old), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), tc.gone)
			b.going(taskB)
			b.ps.noteHands(func(n *handNotes) { n.goneAt = n.goneAt.Add(-tc.ago) })
			b.expect(t, taskA, tc.unasked)
		})
	}
}

func TestAQuestionStaysOnceTheTaskItWaitsForIsGone(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskB, "ongoing", claude))
	b.runCommand(t)
	b.wantAsked(t, taskA)
	m := &Manager{servers: map[int64]*WorkspaceServer{1: b.ps}}
	m.TaskGoing(2, *b.task(taskB))
	if !b.ps.hands().goneAt.IsZero() {
		t.Error("noted for another workspace")
	}
	m.TaskGoing(1, *b.task(taskB))
	b.tasks = b.tasks[:1]
	b.ps.RecheckRequests(context.Background())
	b.wantStillWaiting(t)
	callNamed(b.ps, "req-1").filedAt = time.Now().Add(-100 * old) // however long it waits
	b.task(taskA).Messages[0].CreatedAt = time.Now().Add(-100 * old)
	b.ps.RecheckRequests(context.Background())
	b.wantStillWaiting(t)
}

// Every task given lately has a say, not the last one alone, and also one read
// through agentrq-ws, which has a session of its own.
func TestEveryTaskGivenLatelyHasASay(t *testing.T) {
	t.Run("two pushed", func(t *testing.T) {
		b := pushable(t, agentTask(taskB, "notstarted"), allowingAll(agentTask(taskC, "notstarted")))
		b.push(taskB)
		b.push(taskC)
		b.expect(t, taskC, false)
	})
	t.Run("read through agentrq-ws", func(t *testing.T) {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"))
		if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(cliSession(t, b.ps)), GetTaskParams{}); res.IsError {
			t.Fatalf("get failed: %s", toolResultText(res))
		}
		b.expect(t, taskA, false)
	})
	t.Run("to another agent, naming none then", func(t *testing.T) {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"))
		b.ps.noteGiven("acp1:x", *b.task(taskB))
		b.task(taskB).Status, b.task(taskB).ChosenAgentID, b.task(taskB).UpdatedAt = "ongoing", agentID("codex"), time.Now()
		b.expect(t, taskA, true)
	})
}

// With nothing ongoing any not started task may be the one, unless the session was
// given one by then: not later, and not another agent.
func TestWhichNotStartedTaskIsKnown(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name          string
		before, after func(*testing.T, *taskBoard)
		unasked       bool
	}{
		{"none given", nil, nil, false},
		{"given before", func(_ *testing.T, b *taskBoard) { b.push(taskC) }, nil, true},
		{"given after it was asked", nil, func(_ *testing.T, b *taskBoard) { b.push(taskC) }, false},
		{"given to another agent", func(_ *testing.T, b *taskBoard) { b.ps.noteGiven("acp1:x", agentTask(taskC, "notstarted")) }, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := pushable(t, allowingAll(namedTask(taskA, "blocked", claude)), namedTask(taskB, "notstarted", claude), allowingAll(namedTask(taskC, "notstarted", claude)))
			putOn(b.ps, "sess-agent", taskA)
			if tc.before != nil {
				tc.before(t, b)
			}
			b.runCommand(t)
			if tc.after != nil {
				tc.after(t, b)
				b.ps.RecheckRequests(ctx)
			}
			if tc.unasked {
				b.wantUnasked(t, taskC)
				return
			}
			b.wantStillWaiting(t)
		})
	}
	b := pushable(t, namedTask(taskC, "notstarted", claude))
	b.push(taskC)
	first := b.ps.hands().given[0].first
	b.push(taskC)
	if again := b.ps.hands().given; len(again) != 1 || !again[0].first.Equal(first) || !again[0].at.After(first) {
		t.Errorf("given %+v, want once, first at %v", again, first)
	}
}

// A push that fails gives its session nothing.
func TestAPushThatFailsGivesNothing(t *testing.T) {
	b := pushable(t, namedTask(taskC, "notstarted", claude))
	listen(t, b.ps, "sess-cut").muted.Store(true)
	b.ps.SendChannelNotification(context.Background(), taskC, "a message")
	if given := b.ps.hands().given; len(given) != 1 || given[0].sessID != "sess-agent" {
		t.Errorf("given %+v, want to the session it reached alone", given)
	}
}

// readByID has a session read a task by its id.
func (b *taskBoard) readByID(t *testing.T, ss *mcp.ServerSession, id int64) {
	t.Helper()
	if res, _, _ := b.ps.handleGetTask(context.Background(), callOn(ss), GetTaskParams{TaskID: monoflake.ID(id).String()}); res.IsError {
		t.Fatalf("get failed: %s", toolResultText(res))
	}
}

// readsAgo has what was read by id read earlier.
func (b *taskBoard) readsAgo(ago time.Duration) {
	b.ps.noteHands(func(n *handNotes) {
		for i := range n.reads {
			n.reads[i].at = n.reads[i].at.Add(-ago)
		}
	})
}

// A not started or blocked task read by its id lately has a say, if it is the
// agent's to run, or was.
func TestATaskReadByItsIDHasASay(t *testing.T) {
	changed := func(status, assignee, agent string) func(*entity.Task) {
		return func(o *entity.Task) {
			o.Status, o.Assignee, o.ChosenAgentID, o.UpdatedAt = status, assignee, agentID(agent), time.Now()
		}
	}
	untouched := namedTask(taskB, "blocked", claude)
	untouched.UpdatedAt = time.Now().Add(-old)
	for _, tc := range []struct {
		name    string
		task    entity.Task
		ago     time.Duration
		cli     bool
		then    func(*entity.Task)
		unasked bool
	}{
		{"off", agentTask(taskB, "notstarted"), 0, false, nil, false},
		{"off, a while ago", agentTask(taskB, "notstarted"), recent, false, nil, false},
		{"off, longer ago", agentTask(taskB, "notstarted"), old, false, nil, true},
		{"off, through agentrq-ws", agentTask(taskB, "notstarted"), 0, true, nil, false},
		{"off, blocked before", untouched, 0, false, nil, false},
		{"on", allowingAll(agentTask(taskB, "notstarted")), 0, false, nil, true},
		{"another agent's", namedTask(taskB, "notstarted", "codex"), 0, false, nil, true},
		{"another agent's, started since", namedTask(taskB, "notstarted", "codex"), 0, false, changed("ongoing", "agent", "codex"), true},
		{"another agent's, handed to this one since", namedTask(taskB, "notstarted", "codex"), 0, false, changed("notstarted", "agent", claude), false},
		{"handed to another agent since", agentTask(taskB, "notstarted"), 0, false, changed("ongoing", "agent", "codex"), false},
		{"longer ago, and handed on lately", agentTask(taskB, "notstarted"), old, false, changed("ongoing", "agent", "codex"), true},
		{"taken by the human since", allowingAll(agentTask(taskB, "notstarted")), 0, false, changed("notstarted", "human", claude), false},
		{"longer ago, and taken by the human lately", allowingAll(agentTask(taskB, "notstarted")), old, false, changed("notstarted", "human", claude), true},
		{"the human's", humanTask(taskB, "notstarted"), 0, false, nil, true},
		{"closed", agentTask(taskB, "completed"), 0, false, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), tc.task)
			reader := b.ss
			if tc.cli {
				reader = cliSession(t, b.ps)
			}
			b.readByID(t, reader, taskB)
			b.readsAgo(tc.ago)
			if tc.then != nil {
				tc.then(b.task(taskB))
			}
			b.expect(t, taskA, tc.unasked)
		})
	}
	t.Run("by another agent's tools", func(t *testing.T) {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"))
		namedSession(t, b.ps, "sess-tools")
		b.ps.streamTokens = map[string]string{"sess-tools": "codex-token"}
		b.ps.streaming["sess-tools"] = 1
		b.readByID(t, b.session(t, "sess-tools"), taskB)
		b.expect(t, taskA, true)
	})
	t.Run("after it was asked", func(t *testing.T) {
		b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), namedTask(taskC, "ongoing", claude), agentTask(taskB, "notstarted"))
		putOn(b.ps, "sess-agent", taskA)
		b.runCommand(t)
		b.wantAsked(t, taskA)
		b.readByID(t, b.ss, taskB)
		b.task(taskC).AllowAllCommands = true
		b.ps.AllowOutstandingRequests(context.Background(), taskC)
		awaitVerdict(t, b.link, "req-1=allow")
	})
}

// A read by id may be a look alone: another not started task keeps its say, and
// the request stays with the task given.
func TestAReadByIDTellsNotWhatTheSessionIsOn(t *testing.T) {
	parked := func() *taskBoard {
		b := pushable(t, allowingAll(namedTask(taskA, "blocked", claude)), namedTask(taskB, "notstarted", claude), allowingAll(namedTask(taskC, "notstarted", claude)))
		putOn(b.ps, "sess-agent", taskA)
		return b
	}
	b := parked()
	b.readByID(t, b.ss, taskC)
	b.expect(t, taskA, false)

	b = parked() // nor does one long ago outlast the task given
	b.readByID(t, b.ss, taskB)
	b.readsAgo(old)
	b.push(taskC)
	b.expect(t, taskC, true)

	b = pushable(t, allowingAll(agentTask(taskB, "notstarted")), allowingAll(agentTask(taskC, "notstarted")))
	b.push(taskB)
	b.readByID(t, b.ss, taskC)
	b.expect(t, taskB, true)
}

// However much is read, no given task is forgotten for it, and what is forgotten
// of the reads counts as read.
func TestTheReadsRememberedAreBounded(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"), allowingAll(namedTask(taskC, "notstarted", claude)))
	b.ps.noteGiven("sess-agent", *b.task(taskC))
	b.readByID(t, b.ss, taskB)
	for range givenKept {
		b.readByID(t, b.ss, taskC)
	}
	notes := b.ps.hands()
	if len(notes.given) != 1 || !notes.from.IsZero() || len(notes.reads) != givenKept || notes.reads[0].id != taskC || notes.readsFrom.IsZero() {
		t.Errorf("kept %d given from %v and %d reads from %v", len(notes.given), notes.from, len(notes.reads), notes.readsFrom)
	}
	b.expect(t, taskA, false)
}

// For a while after a start it is not known what was given before: every not
// started task that may have been has a say, and those alone.
func TestANotStartedTaskAfterAStart(t *testing.T) {
	for _, tc := range []struct {
		name    string
		age     time.Duration
		task    entity.Task
		unasked bool
	}{
		{"off", recent, agentTask(taskB, "notstarted"), false},
		{"on", recent, allowingAll(agentTask(taskB, "notstarted")), true},
		{"another agent's", recent, namedTask(taskB, "notstarted", "codex"), true},
		{"the human's", recent, humanTask(taskB, "notstarted"), true},
		{"off, later", old, agentTask(taskB, "notstarted"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), tc.task)
			b.ps.handNotes.from = time.Now().Add(-tc.age)
			b.expect(t, taskA, tc.unasked)
		})
	}
	before := time.Now()
	ps, _, _ := extended(t)
	if from := ps.hands().from; from.Before(before) || from.After(time.Now()) {
		t.Errorf("a new server remembers from %v, want from when it was made", from)
	}
}

// What is remembered is bounded, and what is forgotten counts as before a start.
func TestTheGivenTasksRememberedAreBounded(t *testing.T) {
	b := newTaskBoard(t)
	for i := range givenKept + 2 {
		b.ps.noteGiven("sess-agent", entity.Task{ID: int64(1000 + i)})
	}
	b.ps.noteGiven("sess-agent", entity.Task{ID: 1002}) // again
	notes := b.ps.hands()
	if len(notes.given) != givenKept || notes.given[0].id != 1003 || notes.from.IsZero() || notes.from.After(notes.given[0].at) {
		t.Errorf("kept %d from %v, the first %+v", len(notes.given), notes.from, notes.given[0])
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

// A task read by a caller with no session is given to the workspace, and is no
// place for a request.
func TestATaskGivenToNoSession(t *testing.T) {
	b := boardBesideCodex(t, allowingAll(namedTask(taskA, "ongoing", claude)), agentTask(taskB, "notstarted"))
	b.ps.noteGiven("", *b.task(taskB))
	if got := b.ps.givenInstead(context.Background(), "", agentlink.PermissionRequest{}, 0); got != 0 {
		t.Errorf("shown on %d, want none", got)
	}
	b.expect(t, taskA, false)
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
