// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
)

func newTask(id int64) entity.Task {
	return entity.Task{ID: id, Status: "notstarted", Assignee: "agent", CreatedAt: time.Now()}
}

func handOverTo(ps *WorkspaceServer, t entity.Task, content string) {
	ps.SendChannelNotification(agentlink.WithHandOver(context.Background(), t.Status, t.Body), t.ID, content)
}

// An agent that connects asks for work while the push of a task just created is
// still on its way.
func TestATaskOfferedAtConnectIsNotPushedAgain(t *testing.T) {
	ps := pushServer(t)
	link := attachLink(ps, "native")
	link.queues = true
	task := newTask(7)
	ps.getTask = func(context.Context, int64) (entity.Task, error) { return task, nil }

	ps.pollOnce(pendingTaskRepo(task))
	handOverTo(ps, task, "the push at creation")

	if got := link.got(); len(got) != 1 {
		t.Fatalf("handed over %d times: %v", len(got), got)
	}
}

type slowLink struct {
	*fakeLink
	entered, release chan struct{}
}

func (l slowLink) DeliverTask(ctx context.Context, taskID int64, content string, attachments ...agentlink.Attachment) {
	l.entered <- struct{}{}
	<-l.release
	l.fakeLink.DeliverTask(ctx, taskID, content, attachments...)
}

// Neither has reached the link when the other looks.
func TestASecondHandOverWhileOneIsUnderWayDoesNothing(t *testing.T) {
	ps := pushServer(t)
	link := slowLink{&fakeLink{id: "native"}, make(chan struct{}, 2), make(chan struct{})}
	ps.AttachAgentLink(link)

	done := make(chan struct{})
	go func() {
		defer close(done)
		handOverTo(ps, newTask(7), "first")
	}()
	<-link.entered
	handOverTo(ps, newTask(7), "second")
	close(link.release)
	<-done

	if got := link.got(); len(got) != 1 {
		t.Fatalf("handed over %d times: %v", len(got), got)
	}
}

func TestATaskNoLongerTheAgentsIsNotHandedOver(t *testing.T) {
	for name, tc := range map[string]struct {
		row  entity.Task
		err  error
		goes bool
	}{
		"closed":      {row: entity.Task{Status: "rejected", Assignee: "agent"}},
		"done":        {row: entity.Task{Status: "completed", Assignee: "agent"}},
		"stopped":     {row: entity.Task{Status: "blocked", Assignee: "agent"}},
		"taken":       {row: entity.Task{Status: "notstarted", Assignee: "human"}},
		"scheduled":   {row: entity.Task{Status: "cron", Assignee: "agent"}},
		"moved":       {err: entity.ErrNotFound},
		"ongoing":     {row: entity.Task{Status: "ongoing", Assignee: "agent"}, goes: true},
		"unreadable":  {err: errors.New("down"), goes: true},
		"not started": {row: entity.Task{Status: "notstarted", Assignee: "agent"}, goes: true},
	} {
		t.Run(name, func(t *testing.T) {
			ps := pushServer(t)
			link := attachLink(ps, "native")
			ps.getTask = func(context.Context, int64) (entity.Task, error) { return tc.row, tc.err }

			handOverTo(ps, newTask(7), "go")

			if got := len(link.got()) == 1; got != tc.goes {
				t.Errorf("handed over: %v, want %v", got, tc.goes)
			}
			if got := ps.TaskStillStands(context.Background(), 7, "notstarted"); got != tc.goes {
				t.Errorf("still stands: %v, want %v", got, tc.goes)
			}
		})
	}
}

// A blocked task given to an agent again is handed over as it is.
func TestABlockedTaskHandedOverAsBlockedStands(t *testing.T) {
	if !stands(entity.Task{Status: "blocked", Assignee: "agent"}, "blocked") {
		t.Fatal("not handed over")
	}
	// Whatever a brief behind a turn of its own is asked at.
	if stands(entity.Task{Status: "cron", Assignee: "agent"}, "ongoing") {
		t.Fatal("a schedule is started")
	}
}

// handOverRig is a waitingRig whose task is not started.
func handOverRig(t *testing.T) (*waitingRig, entity.Task) {
	r := newWaitingRig(t)
	r.rows.set(func() { r.rows.tasks[0].Status = "notstarted" })
	return r, newTask(waitedTask)
}

// confirmed waits until no ping is out for a push.
func confirmed(t *testing.T, ps *WorkspaceServer) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ps.confirmingMu.Lock()
		n := len(ps.confirming)
		ps.confirmingMu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still confirming")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAnMCPAgentHasATaskOncePerStream(t *testing.T) {
	r, task := handOverRig(t)
	c, stop := r.connect(t, true)

	handOverTo(r.ps, task, "one")
	c.waitPushes(t, 1)
	handOverTo(r.ps, task, "two") // before its ping is answered or after
	confirmed(t, r.ps)
	handOverTo(r.ps, task, "three")
	c.quiet(t, 1)

	// Another stream is another connection.
	stop()
	again, _ := r.connect(t, true)
	deadline := time.Now().Add(5 * time.Second)
	for len(again.got()) == 0 && time.Now().Before(deadline) {
		handOverTo(r.ps, task, "four")
		time.Sleep(20 * time.Millisecond)
	}
	again.waitPushes(t, 1)
}

// Not certain it has it: it is given again, as before.
func TestAnMCPAgentThatDoesNotAnswerIsGivenTheTaskAgain(t *testing.T) {
	r, task := handOverRig(t)
	c, _ := r.connect(t, false)

	handOverTo(r.ps, task, "one")
	c.waitPushes(t, 1)
	confirmed(t, r.ps)
	handOverTo(r.ps, task, "two")
	c.waitPushes(t, 2)
}

func TestATaskGivenBackOrClearedAwayIsHandedOverAgain(t *testing.T) {
	for name, forget := range map[string]func(ps *WorkspaceServer){
		"stopped":  func(ps *WorkspaceServer) { ps.SendCancelNotification(context.Background(), waitedTask) },
		"released": func(ps *WorkspaceServer) { ps.ReleaseTask(context.Background(), waitedTask) },
		"started": func(ps *WorkspaceServer) {
			ps.reconcilePreparedTaskIDs(map[int64]struct{}{})
		},
		"context cleared": func(ps *WorkspaceServer) {
			ps.prepareTerminal = func(context.Context, TerminalPrep) error { return nil }
			ps.agentIdentities = map[string]agentlink.ClientInfo{}
			for sessID := range ps.handed[waitedTask] {
				ps.agentIdentities[sessID] = agentlink.ClientInfo{Name: claudeCodeAgent}
			}
			ps.prepareTerminalFor(context.Background(), entity.Task{ID: 99, ClearContext: true}) // waits ClearSettleDelay
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, task := handOverRig(t)
			c, _ := r.connect(t, true)
			handOverTo(r.ps, task, "one")
			c.waitPushes(t, 1)
			confirmed(t, r.ps)

			forget(r.ps)

			handOverTo(r.ps, task, "two")
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				for _, got := range c.got() {
					if got == "two" {
						return
					}
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatalf("not handed over again: %v", c.got())
		})
	}
}

// The offer may be the one the agent gets, so it names the event too.
func TestAnOfferedTaskNamesTheEventToPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		err  error
		want int
	}{
		"added":      {body: "do it", want: 1},
		"once":       {body: "do it" + eventinstruction.Build(eventinstruction.Params{EventName: "built"}), want: 1},
		"unreadable": {body: "do it", err: errors.New("down")},
	} {
		t.Run(name, func(t *testing.T) {
			ps := pushServer(t)
			link := attachLink(ps, "native")
			ps.SetEvents(func(context.Context, entity.GetEventRequest) (*entity.GetEventResponse, error) {
				return &entity.GetEventResponse{Event: entity.Event{Name: "built"}}, tc.err
			})
			task := newTask(7)
			task.Body, task.EventID = tc.body, 9
			ps.getTask = func(context.Context, int64) (entity.Task, error) { return task, nil }

			ps.pollOnce(pendingTaskRepo(task))

			if got := strings.Count(strings.Join(link.got(), ""), "publishEvent"); got != tc.want {
				t.Errorf("named %d times, want %d: %v", got, tc.want, link.got())
			}
		})
	}
}

// The turn of an agent the task was taken from may still be ending.
func TestATaskStoppedOnOneNativeAgentIsHandedToTheNext(t *testing.T) {
	ps := pushServer(t)
	old := attachLink(ps, "old")
	old.holds, old.stopped = map[int64]bool{7: true}, map[int64]bool{7: true}
	task := newTask(7)

	handOverTo(ps, task, "yours now")

	if got := old.got(); len(got) != 1 {
		t.Fatalf("handed over %d times: %v", len(got), got)
	}
}

func TestAFailedPingForgetsOnlyItsOwnHandOver(t *testing.T) {
	ps := pushServer(t)
	ps.noteHanded(7, "s", 2, "")

	ps.forgetHandedOn(7, "s", 1)
	if !ps.wasHanded(7, "s", 2, "") {
		t.Fatal("forgot the later one")
	}
	ps.forgetHandedOn(7, "s", 2)
	if ps.wasHanded(7, "s", 2, "") {
		t.Fatal("still remembered")
	}
}

func TestAClearLeavesWhatAnotherAgentHas(t *testing.T) {
	ps := pushServer(t)
	ps.agentIdentities = map[string]agentlink.ClientInfo{"claude": {Name: claudeCodeAgent}, "other": {Name: "another"}}
	for _, sess := range []string{"claude", "other", "unnamed"} {
		ps.noteHanded(7, sess, 1, "")
	}

	ps.forgetCleared()

	for sess, kept := range map[string]bool{"claude": false, "other": true, "unnamed": false} {
		if got := ps.wasHanded(7, sess, 1, ""); got != kept {
			t.Errorf("%s: remembered %v, want %v", sess, got, kept)
		}
	}
}

func TestAHandTaskAgainIsForgottenByARunningServer(t *testing.T) {
	ps := pushServer(t)
	ps.noteHanded(7, "s", 1, "")
	m := NewManager(func(int64, string) *WorkspaceServer { return ps })

	m.HandTaskAgain(1, 7) // no server yet: none is started
	if !ps.wasHanded(7, "s", 1, "") || len(m.servers) != 0 {
		t.Fatal("a server was started")
	}
	m.Get(1, "u")
	m.HandTaskAgain(1, 7)
	if ps.wasHanded(7, "s", 1, "") {
		t.Fatal("still remembered")
	}
}

// The poller offers only tasks not started again, so a notice about another one
// must not give way to a write that has not ended.
func TestAHandOverThePollerWouldNotRepeatIsNotDropped(t *testing.T) {
	ps := pushServer(t)
	link := slowLink{&fakeLink{id: "native"}, make(chan struct{}, 2), make(chan struct{})}
	ps.AttachAgentLink(link)
	ongoing := entity.Task{ID: 7, Status: "ongoing", Assignee: "agent"}

	var done sync.WaitGroup
	for _, content := range []string{"one", "reassigned"} {
		done.Add(1)
		go func() {
			defer done.Done()
			handOverTo(ps, ongoing, content)
		}()
		select {
		case <-link.entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q was dropped", content)
		}
	}
	close(link.release)
	done.Wait()
}

// What arrives while the terminal settles after a clear may be wiped by it.
func TestAPushMadeWhileAClearSettlesIsNotCountedAsHad(t *testing.T) {
	ps := pushServer(t)
	ps.prepareTerminal = func(context.Context, TerminalPrep) error {
		ps.noteHanded(7, "s", 1, "") // another caller's push, before the wait ends
		return nil
	}

	ps.prepareTerminalFor(context.Background(), entity.Task{ID: 7, ClearContext: true}) // waits ClearSettleDelay

	if ps.wasHanded(7, "s", 1, "") {
		t.Fatal("still remembered")
	}
}

// However the brief was changed, even while its first push was on its way, the
// next offer carries another one than the session was given.
func TestAnEditedBriefIsHandedOverAgain(t *testing.T) {
	ps := pushServer(t)
	ps.noteHanded(7, "s", 1, "old")

	if !ps.wasHanded(7, "s", 1, "old") || ps.wasHanded(7, "s", 1, "new") {
		t.Fatal("the record does not go by the brief")
	}
}

func TestAReassignNoticeNamesTheEvent(t *testing.T) {
	ps := pushServer(t)
	link := attachLink(ps, "native")
	task := newTask(7)
	task.EventID = 9
	ps.getTask = func(context.Context, int64) (entity.Task, error) { return task, nil }
	ps.SetEvents(func(context.Context, entity.GetEventRequest) (*entity.GetEventResponse, error) {
		return &entity.GetEventResponse{Event: entity.Event{Name: "built"}}, nil
	})

	handOverTo(ps, task, "[Task reassigned to agent]")

	if got := strings.Join(link.got(), ""); strings.Count(got, "publishEvent") != 1 {
		t.Fatalf("handed over as %q", got)
	}
}
