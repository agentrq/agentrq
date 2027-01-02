// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package autofork

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

const (
	parentID = int64(10)
	forkID   = int64(20)
	newFork  = int64(30)
	taskID   = int64(48)
)

var (
	userID  = monoflake.ID(100).String()
	errDown = errors.New("down")
)

// fake is everything a Forker asks, with the steps it was asked for in order.
type fake struct {
	mu    sync.Mutex
	steps []string

	task      entity.Task
	taskErr   error
	ongoing   []entity.Task
	listErr   error
	workspace entity.Workspace
	wsErr     error
	sessions  []entity.SessionView
	askedFor  string // the agent sessions were asked for

	checkErr, forkErr, launchErr, moveErr, mergeErr, statusErr error

	room      bool
	named     bool
	connected chan struct{} // closed once the fork's agent is there
	offered   chan int64
	name      string
	left      *agentlink.CutTurn
	closed    *agentlink.CutTurn
}

func (f *fake) step(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, s)
}

func (f *fake) GetTask(context.Context, entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	if f.taskErr != nil {
		return nil, f.taskErr
	}
	return &entity.GetTaskResponse{Task: f.task}, nil
}

func (f *fake) ListTasks(_ context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	if req.Assignee != "agent" || !slices.Equal(req.Status, []string{"ongoing"}) {
		return nil, errors.New("asked for other tasks than the agents' ongoing ones")
	}
	return &entity.ListTasksResponse{Tasks: f.ongoing}, f.listErr
}

func (f *fake) GetWorkspace(context.Context, entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	return &entity.GetWorkspaceResponse{Workspace: f.workspace}, f.wsErr
}

func (f *fake) ActiveSessionsForWorkspace(_ context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error) {
	f.askedFor = req.Agent
	return &entity.ActiveSessionsResponse{Sessions: f.sessions}, nil
}

func (f *fake) ForkWorkspace(_ context.Context, req entity.ForkWorkspaceRequest) (*entity.ForkWorkspaceResponse, error) {
	f.step("fork " + monoflake.ID(req.WorkspaceID).String())
	f.name = req.Name
	return &entity.ForkWorkspaceResponse{Workspace: entity.Workspace{ID: newFork}}, f.forkErr
}

func (f *fake) MoveTask(_ context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	f.step("move")
	if f.moveErr != nil {
		return nil, f.moveErr
	}
	moved := f.task
	moved.WorkspaceID, moved.Status = req.DestinationWorkspaceID, "notstarted"
	return &entity.MoveTaskResponse{Task: moved, LeftTurn: f.left, Restarted: true}, nil
}

func (f *fake) UpdateTaskStatus(_ context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error) {
	f.step("status " + req.Status)
	t := f.task
	t.Status = req.Status
	return &entity.UpdateTaskStatusResponse{Task: t}, f.statusErr
}

func (f *fake) CheckInFork(_ context.Context, _, parent string, s entity.SessionView) error {
	f.step("check " + parent + " " + s.ID)
	return f.checkErr
}

func (f *fake) LaunchInFork(_ context.Context, _, fork string, s entity.SessionView) (*entity.CreateSessionResponse, error) {
	f.step("launch " + fork + " " + s.ID)
	return &entity.CreateSessionResponse{}, f.launchErr
}

func (f *fake) Merge(_ context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error) {
	f.step("merge " + monoflake.ID(rq.WorkspaceID).String())
	return &entity.MergeForkResponse{}, f.mergeErr
}

func (f *fake) IsAgentConnected(int64) bool {
	select {
	case <-f.connected:
		return true
	default:
		return false
	}
}

func (f *fake) IsAgentConnectedAs(int64, string) bool { return f.named }

func (f *fake) HasRoomFor(context.Context, int64, string, int64) bool { return f.room }

func (f *fake) OfferNextTask(_ context.Context, workspaceID int64, _ string) {
	f.offered <- workspaceID
}

func (f *fake) CloseMovedTurn(_ context.Context, _, _ int64, _ string, t *agentlink.CutTurn) {
	f.closed = t
}

// busyAgent is a workspace whose agent is on another task than the one a
// message just resumed, with its session on a machine.
func busyAgent() *fake {
	connected := make(chan struct{})
	close(connected)
	return &fake{
		task:      entity.Task{ID: taskID, WorkspaceID: parentID, Title: "Fix the Poller!", Assignee: "agent", Status: "ongoing", ChosenAgent: "claude-code"},
		ongoing:   []entity.Task{{ID: taskID}, {ID: 49}},
		workspace: entity.Workspace{ID: parentID},
		sessions:  []entity.SessionView{{ID: "s1"}, {ID: "s2"}},
		connected: connected,
		offered:   make(chan int64, 1),
	}
}

func forker(f *fake) *Forker {
	return &Forker{Crud: f, Launcher: f, Merger: f, Servers: f, Bus: eventbus.New(), View: func(t entity.Task) any { return t },
		ReadyWait: 5 * time.Second, ReadyPoll: time.Millisecond, Settle: time.Millisecond}
}

func wantSteps(t *testing.T, f *fake, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.steps, want) {
		t.Errorf("steps = %s, want %s", strings.Join(f.steps, ", "), strings.Join(want, ", "))
	}
}

var eventType = regexp.MustCompile(`"type":"([^"]+)"`)

// events are the types of what a page has been sent.
func events(ch chan []byte) (types []string) {
	for {
		select {
		case e := <-ch:
			types = append(types, string(eventType.FindSubmatch(e)[1]))
		default:
			return types
		}
	}
}

func id(n int64) string { return monoflake.ID(n).String() }

// The task goes to a new fork named after it, where the same agent is started
// before the task is moved, and is offered it once it connects.
func TestTake_ForksForABusyAgent(t *testing.T) {
	f := busyAgent()
	f.connected = make(chan struct{})
	f.left = &agentlink.CutTurn{TaskID: taskID}
	fk := forker(f)
	left, came := fk.Bus.Subscribe(parentID, userID, userID), fk.Bus.Subscribe(newFork, userID, userID)

	got, taken := fk.Take(context.Background(), userID, f.task)
	if !taken || got.WorkspaceID != newFork || got.Status != "notstarted" {
		t.Fatalf("Take = %+v, %v; want the task in the fork", got, taken)
	}
	wantSteps(t, f, "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1", "move")
	if f.name != "fix-the-poller" || f.askedFor != "claude-code" || f.closed != f.left {
		t.Errorf("name %q, agent %q, closed %v", f.name, f.askedFor, f.closed)
	}
	if a, b := events(left), events(came); !slices.Equal(a, []string{"task.deleted"}) || !slices.Equal(b, []string{"task.created"}) {
		t.Errorf("events %v and %v, want the task gone from one and in the other", a, b)
	}
	select {
	case <-f.offered:
		t.Fatal("offered before the fork's agent connected")
	case <-time.After(20 * time.Millisecond):
	}
	close(f.connected)
	select {
	case ws := <-f.offered:
		if ws != newFork {
			t.Errorf("offered in workspace %d, want the fork", ws)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never offered to the fork's agent")
	}
}

// A fork cannot be forked: its parent is.
func TestTake_FromAForkForksTheParent(t *testing.T) {
	f := busyAgent()
	f.task.WorkspaceID = forkID
	f.workspace = entity.Workspace{ID: forkID, ForkOfID: parentID}
	if _, taken := forker(f).Take(context.Background(), userID, f.task); !taken {
		t.Fatal("not taken")
	}
	wantSteps(t, f, "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1", "move")
	<-f.offered
}

// Nothing is done, and the message is pushed as ever, unless the task's agent
// is on another.
func TestTake_LeavesTheRestAlone(t *testing.T) {
	for name, change := range map[string]func(*fake){
		"the human's task":       func(f *fake) { f.task.Assignee = "human" },
		"not ongoing":            func(f *fake) { f.task.Status = "completed" },
		"nothing else ongoing":   func(f *fake) { f.ongoing = f.ongoing[:1] },
		"the agent is free":      func(f *fake) { f.room = true },
		"the tasks are not read": func(f *fake) { f.listErr = errDown },
		"the task is not read":   func(f *fake) { f.taskErr = errDown },
		"its agent is gone":      func(f *fake) { f.sessions = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			change(f)
			if _, taken := forker(f).Take(context.Background(), userID, f.task); taken {
				t.Error("taken")
			}
			wantSteps(t, f)
		})
	}
	if _, taken := (*Forker)(nil).Take(context.Background(), userID, busyAgent().task); taken {
		t.Error("taken by no forker")
	}
}

// Closed by somebody since the message was stored, it is not reopened.
func TestTake_ATaskClosedMeanwhile(t *testing.T) {
	f := busyAgent()
	was := f.task
	f.task.Status = "completed"
	if _, taken := forker(f).Take(context.Background(), userID, was); taken {
		t.Error("taken")
	}
	wantSteps(t, f)
}

// A second message neither forks again nor reaches the busy agent, while the
// first is at it or once the task has gone.
func TestTake_ASecondMessageGoesWithTheFirst(t *testing.T) {
	f := busyAgent()
	fk := forker(f)
	fk.claim(taskID)
	if _, taken := fk.Take(context.Background(), userID, f.task); !taken {
		t.Error("pushed while the task is on its way")
	}
	fk.release(taskID)
	f.taskErr = base.ErrNotFound
	if _, taken := fk.Take(context.Background(), userID, f.task); !taken {
		t.Error("pushed for a task that has gone")
	}
	wantSteps(t, f)
}

// Where no fork can run the task waits its turn, and what was made for it is
// taken back.
func TestTake_QueuesWithoutAFork(t *testing.T) {
	check, fork, launch := "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1"
	merge, queued := "merge "+id(newFork), "status notstarted"
	for name, tc := range map[string]struct {
		change func(*fake)
		want   []string
	}{
		"no machine runs the agent": {func(f *fake) { f.sessions, f.named = nil, true }, []string{queued}},
		"no agent named or running": {func(f *fake) { f.sessions, f.task.ChosenAgent = nil, "" }, []string{queued}},
		"the workspace is not read": {func(f *fake) { f.wsErr = errDown }, []string{queued}},
		"a fork could not run":      {func(f *fake) { f.checkErr = errDown }, []string{check, queued}},
		"no fork is made":           {func(f *fake) { f.forkErr = errDown }, []string{check, fork, queued}},
		"the launch is refused":     {func(f *fake) { f.launchErr = errDown }, []string{check, fork, launch, merge, queued}},
		"the move fails":            {func(f *fake) { f.moveErr = errDown }, []string{check, fork, launch, "move", merge, queued}},
		"the fork is left":          {func(f *fake) { f.launchErr, f.mergeErr = errDown, errDown }, []string{check, fork, launch, merge, queued}},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			tc.change(f)
			fk := forker(f)
			told := fk.Bus.Subscribe(parentID, userID, userID)
			got, taken := fk.Take(context.Background(), userID, f.task)
			if !taken || got.Status != "notstarted" || got.WorkspaceID != parentID {
				t.Errorf("Take = %+v, %v; want it queued where it is", got, taken)
			}
			wantSteps(t, f, tc.want...)
			if e := events(told); !slices.Equal(e, []string{"status.updated"}) {
				t.Errorf("events %v", e)
			}
		})
	}
}

// Neither forked nor queued, the message is pushed rather than lost.
func TestTake_PushesWhenItCannotQueue(t *testing.T) {
	f := busyAgent()
	f.checkErr, f.statusErr = errDown, errDown
	if got, taken := forker(f).Take(context.Background(), userID, f.task); taken || got.Status != "ongoing" {
		t.Errorf("Take = %+v, %v; want it left as it was", got, taken)
	}
}

// An agent that never connects is not waited for for good; the queue offers
// the task if it does later.
func TestOfferOnceReady_GivesUp(t *testing.T) {
	f := busyAgent()
	f.connected = make(chan struct{})
	fk := forker(f)
	fk.ReadyWait = 5 * time.Millisecond
	fk.offerOnceReady(context.Background(), userID, newFork)
	if len(f.offered) != 0 {
		t.Error("offered to nobody")
	}
}

// The waits default: an agent already there is offered the task past Claude
// Code's settling.
func TestOfferOnceReady_Defaults(t *testing.T) {
	f := busyAgent()
	fk := forker(f)
	fk.ReadyWait = 0
	start := time.Now()
	fk.offerOnceReady(context.Background(), userID, newFork)
	if len(f.offered) != 1 || time.Since(start) < defaultSettle {
		t.Errorf("offered %d after %v", len(f.offered), time.Since(start))
	}
}
