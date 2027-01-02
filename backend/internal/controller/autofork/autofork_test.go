// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package autofork

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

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

	room    bool
	named   bool
	started int64                // the machine session the agent's link names
	byID    []entity.SessionView // found only when asked for no agent
	allErr  error                // what that is answered with

	sessionsErr error
	connected   chan struct{} // closed once the fork's agent is there
	offered     chan int64
	name        string
	left        *agentlink.CutTurn
	closed      *agentlink.CutTurn

	moved    bool               // the task is in the fork, whatever moveErr says
	holds    int                // how often the task is held now
	launches chan struct{}      // the launch waits for it, or for its context
	merges   []bool             // whether each merge deletes the folder
	awaits   bool               // the fork was asked for as one made for a task
	empty    []entity.Workspace // the forks left without their task
	emptyErr error
	before   time.Time // the forks left were asked for as made before it
	mergeOf  []entity.MergeForkRequest
	merging  func()
}

func (f *fake) HoldTask(int64, string, int64) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holds++
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.holds--
	}
}

func (f *fake) step(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, s)
}

func (f *fake) GetTask(_ context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.taskErr != nil {
		return nil, f.taskErr
	}
	t := f.task
	if f.moved {
		t.WorkspaceID, t.Status = newFork, "notstarted"
	}
	if req.WorkspaceID != t.WorkspaceID {
		return nil, base.ErrNotFound
	}
	return &entity.GetTaskResponse{Task: t}, nil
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
	if req.Agent == "" && f.started != 0 {
		return &entity.ActiveSessionsResponse{Sessions: f.byID}, f.allErr
	}
	f.askedFor = req.Agent
	return &entity.ActiveSessionsResponse{Sessions: f.sessions}, f.sessionsErr
}

func (f *fake) ForkWorkspace(_ context.Context, req entity.ForkWorkspaceRequest) (*entity.ForkWorkspaceResponse, error) {
	f.step("fork " + monoflake.ID(req.WorkspaceID).String())
	f.name, f.awaits = req.Name, req.AwaitsTask
	return &entity.ForkWorkspaceResponse{Workspace: entity.Workspace{ID: newFork}}, f.forkErr
}

func (f *fake) ForksWithoutTheirTask(_ context.Context, before time.Time) ([]entity.Workspace, error) {
	f.before = before
	return f.empty, f.emptyErr
}

func (f *fake) MoveTask(_ context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	f.step("move")
	if f.moveErr != nil {
		return nil, f.moveErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moved = true
	moved := f.task
	moved.WorkspaceID, moved.Status = req.DestinationWorkspaceID, "notstarted"
	return &entity.MoveTaskResponse{Task: moved, LeftTurn: f.left, Restarted: true}, nil
}

func (f *fake) UpdateTaskStatus(ctx context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error) {
	f.step("status " + req.Status)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr == nil && f.task.Status == entity.GetStatusFrom(ctx) {
		f.task.Status = req.Status
	}
	return &entity.UpdateTaskStatusResponse{Task: f.task}, f.statusErr
}

func (f *fake) CheckInFork(_ context.Context, _, parent string, s entity.SessionView) error {
	f.step("check " + parent + " " + s.ID)
	return f.checkErr
}

func (f *fake) LaunchInFork(ctx context.Context, _, fork string, s entity.SessionView) (*entity.CreateSessionResponse, error) {
	f.step("launch " + fork + " " + s.ID)
	if f.launches != nil {
		select {
		case <-f.launches:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &entity.CreateSessionResponse{}, f.launchErr
}

func (f *fake) Merge(_ context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.merges, f.mergeOf = append(f.merges, rq.DeleteFolder), append(f.mergeOf, rq)
	if f.merging != nil {
		f.merging()
	}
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

func (f *fake) MachineSessionOf(int64, string) int64 { return f.started }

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
		ReadyWait: 5 * time.Second, ReadyPoll: time.Millisecond, Settle: time.Millisecond, UndoPause: time.Millisecond}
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

	got, taken := fk.Take(context.Background(), userID, f.task, true)
	if !taken || got.WorkspaceID != newFork || got.Status != "notstarted" {
		t.Fatalf("Take = %+v, %v; want the task in the fork", got, taken)
	}
	wantSteps(t, f, "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1", "move")
	if !f.awaits {
		t.Error("the fork is not marked as made for a task: killed here, a server would leave it for good")
	}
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
	if _, taken := forker(f).Take(context.Background(), userID, f.task, true); !taken {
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
			if _, taken := forker(f).Take(context.Background(), userID, f.task, true); taken {
				t.Error("taken")
			}
			wantSteps(t, f)
		})
	}
	if _, taken := (*Forker)(nil).Take(context.Background(), userID, busyAgent().task, true); taken {
		t.Error("taken by no forker")
	}
}

// Closed by somebody since the message was stored, it is not reopened.
func TestTake_ATaskClosedMeanwhile(t *testing.T) {
	f := busyAgent()
	was := f.task
	f.task.Status = "completed"
	if _, taken := forker(f).Take(context.Background(), userID, was, true); taken {
		t.Error("taken")
	}
	wantSteps(t, f)
}

// wantMerges waits for the merges made in the background: with the folder, but
// for the last try.
func wantMerges(t *testing.T, f *fake, want ...bool) {
	t.Helper()
	var got []bool
	for range 1000 {
		f.mu.Lock()
		got = slices.Clone(f.merges)
		f.mu.Unlock()
		if len(got) >= len(want) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !slices.Equal(got, want) {
		t.Errorf("merges %v, want %v", got, want)
	}
}

func atLaunch(t *testing.T, f *fake) {
	t.Helper()
	for range 5000 {
		f.mu.Lock()
		n, holds := len(f.steps), f.holds
		f.mu.Unlock()
		if n == 3 {
			if holds != 1 {
				t.Error("the workspace may push on the task while its fork is made")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no launch")
}

// Two messages at once: the second, which finds the task ongoing, reaches no
// busy agent. It waits for the fork and is answered where the task went.
func TestTake_TwoMessagesAtOnce(t *testing.T) {
	for name, second := range map[string]func(fk *Forker, f *fake, launched chan struct{}) (entity.Task, bool){
		"stored before the first asks": func(fk *Forker, f *fake, launched chan struct{}) (entity.Task, bool) {
			close(launched)
			return fk.Take(context.Background(), userID, f.task, false)
		},
		"stored while the fork is made": func(fk *Forker, f *fake, launched chan struct{}) (entity.Task, bool) {
			was := f.task
			atLaunch(t, f)
			time.AfterFunc(5*time.Millisecond, func() { close(launched) })
			return fk.Take(context.Background(), userID, was, false)
		},
		"that resumed it too": func(fk *Forker, f *fake, launched chan struct{}) (entity.Task, bool) {
			was := f.task
			atLaunch(t, f)
			close(launched)
			return fk.Take(context.Background(), userID, was, true)
		},
		"asking once the first is done": func(fk *Forker, f *fake, launched chan struct{}) (entity.Task, bool) {
			was := f.task
			close(launched)
			<-f.offered
			f.offered <- 0
			return fk.Take(context.Background(), userID, was, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			f.launches = make(chan struct{})
			fk := forker(f)
			arrived := fk.Arriving(taskID)
			first := make(chan bool)
			go func() {
				defer arrived()
				if name == "stored before the first asks" {
					time.Sleep(10 * time.Millisecond) // storing it takes a while
				}
				_, taken := fk.Take(context.Background(), userID, f.task, true)
				first <- taken
			}()
			type answer struct {
				t     entity.Task
				taken bool
			}
			other := make(chan answer)
			go func() {
				got, taken := second(fk, f, f.launches)
				other <- answer{got, taken}
			}()
			if !<-first {
				t.Error("the first was pushed")
			}
			if a := <-other; !a.taken || a.t.WorkspaceID != newFork {
				t.Errorf("the second: %+v, want it with the task in the fork", a)
			}
			wantSteps(t, f, "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1", "move")
			if f.holds != 0 {
				t.Error("still held")
			}
		})
	}
}

// What a message that resumed nothing finds.
func TestTake_AMessageThatResumedNothing(t *testing.T) {
	ask := func(f *fake, change func(*Forker)) (entity.Task, bool) {
		fk := forker(f)
		if change != nil {
			change(fk)
		}
		was := f.task
		was.Status = "ongoing"
		if f.task.Status == "notstarted" {
			was = f.task
		}
		return fk.Take(context.Background(), userID, was, false)
	}
	over := func(taken bool) func(*Forker) {
		return func(fk *Forker) { fk.finish(taskID, fk.claim(taskID), entity.Task{WorkspaceID: newFork}, taken) }
	}
	for name, tc := range map[string]struct {
		change func(*fake)
		run    func(*Forker)
		taken  bool
	}{
		"its own agent is on the task":           {nil, nil, false},
		"queued, and the agent is busy":          {func(f *fake) { f.task.Status = "notstarted" }, nil, true},
		"queued, and the agent is free":          {func(f *fake) { f.task.Status, f.room = "notstarted", true }, nil, false},
		"the run before it pushed":               {nil, over(false), false},
		"the run before it queued the task":      {func(f *fake) { f.task.Status = "notstarted" }, over(true), true},
		"the task has gone with a run":           {func(f *fake) { f.taskErr = base.ErrNotFound }, over(true), true},
		"the task has gone, but not with a run":  {func(f *fake) { f.taskErr = base.ErrNotFound }, over(false), true},
		"the task is not read after a run":       {func(f *fake) { f.taskErr = errDown }, over(true), false},
		"a run that does not end, and its limit": {nil, func(fk *Forker) { fk.ForkLimit = -followMargin; fk.claim(taskID) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			if tc.change != nil {
				tc.change(f)
			}
			if _, taken := ask(f, tc.run); taken != tc.taken {
				t.Errorf("taken %v, want %v", taken, tc.taken)
			}
			wantSteps(t, f)
		})
	}
}

// A machine that hangs does not hold the person's answer: the task is queued
// by then, and the fork taken back later.
func TestTake_AHangingMachine(t *testing.T) {
	f := busyAgent()
	f.launches = make(chan struct{})
	fk := forker(f)
	fk.ForkLimit = 20 * time.Millisecond
	start := time.Now()
	got, taken := fk.Take(context.Background(), userID, f.task, true)
	if !taken || got.Status != "notstarted" || got.WorkspaceID != parentID {
		t.Errorf("Take = %+v, %v; want it queued where it is", got, taken)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("answered after %v", d)
	}
	wantMerges(t, f, true)
}

// A move that failed only after the task had moved is one that worked.
func TestTake_AMoveThatFailedLate(t *testing.T) {
	f := busyAgent()
	fk := forker(f)
	was := f.task
	f.moveErr = errDown
	fk.Launcher = movesAtLaunch{f}
	came := fk.Bus.Subscribe(newFork, userID, userID)
	got, taken := fk.Take(context.Background(), userID, was, true)
	if !taken || got.WorkspaceID != newFork {
		t.Errorf("Take = %+v, %v; want the task in the fork", got, taken)
	}
	if <-f.offered != newFork || !slices.Equal(events(came), []string{"task.created"}) {
		t.Error("the fork's agent or its page is not told")
	}
	wantMerges(t, f)
}

// movesAtLaunch has the task in the fork by the time the move answers.
type movesAtLaunch struct{ *fake }

func (m movesAtLaunch) LaunchInFork(ctx context.Context, u, fork string, s entity.SessionView) (*entity.CreateSessionResponse, error) {
	m.mu.Lock()
	m.moved = true
	m.mu.Unlock()
	return m.fake.LaunchInFork(ctx, u, fork, s)
}

// A task closed or deleted while its fork was tried is not reopened.
func TestQueue_ATaskNoLongerOngoing(t *testing.T) {
	f := busyAgent()
	was := f.task
	f.task.Status = "completed"
	if got, taken := forker(f).queue(context.Background(), userID, was); !taken || got.Status != "completed" {
		t.Errorf("queue = %+v, %v", got, taken)
	}
	f.statusErr = base.ErrNotFound
	if _, taken := forker(f).queue(context.Background(), userID, was); !taken {
		t.Error("pushed for a task that has gone")
	}
}

// What is known of a task is forgotten once nobody writes in it.
func TestArriving_IsForgotten(t *testing.T) {
	(*Forker)(nil).Arriving(taskID)()
	fk := forker(busyAgent())
	arrived := fk.Arriving(taskID)
	if len(fk.tasks) != 1 {
		t.Error("not noted")
	}
	arrived()
	arrived()
	if len(fk.tasks) != 0 {
		t.Error("kept")
	}

	fk.Remember = time.Millisecond
	fk.finish(taskID, fk.claim(taskID), entity.Task{}, true)
	later := fk.claim(taskID) // its end is not that of the one before
	time.Sleep(20 * time.Millisecond)
	if fk.tasks[taskID].run != later {
		t.Error("a run under way is forgotten")
	}
	fk.finish(taskID, later, entity.Task{}, true)
	for range 1000 {
		fk.mu.Lock()
		n := len(fk.tasks)
		fk.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Error("a run that is over is kept")
}

// The waits for a fork default too, and the message that finds its task gone
// goes with it.
func TestTake_ATaskMovedSinceItWasResumed(t *testing.T) {
	f := busyAgent()
	was := f.task
	f.taskErr = base.ErrNotFound
	if _, taken := forker(f).Take(context.Background(), userID, was, true); !taken {
		t.Error("pushed for a task that has gone")
	}
	wantSteps(t, f)
}

func TestUndo_DefaultPause(t *testing.T) {
	f := busyAgent()
	fk := forker(f)
	fk.UndoPause = 0
	fk.undo(context.Background(), userID, newFork)
	wantMerges(t, f, true)
}

// Taken back by TakeBackLeft meanwhile, a fork is not tried for again.
func TestUndo_AForkAlreadyGone(t *testing.T) {
	f := busyAgent()
	f.mergeErr = base.ErrNotFound
	log := logged(t)
	forker(f).undo(context.Background(), userID, newFork)
	wantMerges(t, f, true)
	if log.Len() != 0 {
		t.Errorf("logged %q", log)
	}
}

// Every fork left without its task is taken back with its folder, by its own
// account; one that cannot be yet is left for the next time.
func TestTakeBackLeft(t *testing.T) {
	two := []entity.Workspace{{ID: newFork, UserID: 100}, {ID: 31, UserID: 101}}
	all := []entity.MergeForkRequest{{UserID: userID, WorkspaceID: newFork, DeleteFolder: true}, {UserID: id(101), WorkspaceID: 31, DeleteFolder: true}}
	for name, tc := range map[string]struct {
		change func(*fake)
		want   []entity.MergeForkRequest
		log    string
	}{
		"taken back":             {func(*fake) {}, all, "took back a fork"},
		"the machine is away":    {func(f *fake) { f.mergeErr = errDown }, all, "not taken back yet"},
		"another server's":       {func(f *fake) { f.mergeErr = base.ErrNotFound }, all, ""},
		"the forks are not read": {func(f *fake) { f.emptyErr = errDown }, nil, "could not look"},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			f.empty = two
			tc.change(f)
			log := logged(t)
			start := time.Now()
			forker(f).TakeBackLeft(context.Background())
			if !slices.Equal(f.mergeOf, tc.want) {
				t.Errorf("merged %+v, want %+v", f.mergeOf, tc.want)
			}
			if got := log.String(); !strings.Contains(got, tc.log) || tc.log == "" && got != "" {
				t.Errorf("logged %q, want %q", got, tc.log)
			}
			// One still being made is none that was left.
			if age := start.Sub(f.before); age < defaultForkLimit+2*writeLimit || age > leftAfter {
				t.Errorf("asked for forks %v old", age)
			}
		})
	}
}

// A server that stops ends the merge it is in, and begins no other.
func TestTakeBackLeft_AServerThatStops(t *testing.T) {
	f := busyAgent()
	f.empty = []entity.Workspace{{ID: newFork, UserID: 100}, {ID: 31, UserID: 100}}
	ctx, stop := context.WithCancel(context.Background())
	f.merging = stop
	forker(f).TakeBackLeft(ctx)
	wantMerges(t, f, true)
}

// Where no fork can run the task waits its turn, and what was made for it is
// taken back.
func TestTake_QueuesWithoutAFork(t *testing.T) {
	check, fork, launch := "check "+id(parentID)+" s1", "fork "+id(parentID), "launch "+id(newFork)+" s1"
	queued := "status notstarted"
	for name, tc := range map[string]struct {
		change func(*fake)
		want   []string
	}{
		"no machine runs the agent": {func(f *fake) { f.sessions, f.named = nil, true }, []string{queued}},
		"no agent named or running": {func(f *fake) { f.sessions, f.task.ChosenAgent = nil, "" }, []string{queued}},
		"the workspace is not read": {func(f *fake) { f.wsErr = errDown }, []string{queued}},
		"a fork could not run":      {func(f *fake) { f.checkErr = errDown }, []string{check, queued}},
		"no fork is made":           {func(f *fake) { f.forkErr = errDown }, []string{check, fork, queued}},
		"the launch is refused":     {func(f *fake) { f.launchErr = errDown }, []string{check, fork, launch, queued}},
		"the move fails":            {func(f *fake) { f.moveErr = errDown }, []string{check, fork, launch, "move", queued}},
		"the fork is left":          {func(f *fake) { f.launchErr, f.mergeErr = errDown, errDown }, []string{check, fork, launch, queued}},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			tc.change(f)
			fk := forker(f)
			told := fk.Bus.Subscribe(parentID, userID, userID)
			got, taken := fk.Take(context.Background(), userID, f.task, true)
			if !taken || got.Status != "notstarted" || got.WorkspaceID != parentID {
				t.Errorf("Take = %+v, %v; want it queued where it is", got, taken)
			}
			wantSteps(t, f, tc.want...)
			var merges []bool
			if slices.Contains(tc.want, launch) {
				merges = []bool{true}
			}
			if f.mergeErr != nil {
				merges = append(slices.Repeat([]bool{true}, undoTries-1), false)
			}
			wantMerges(t, f, merges...)
			if e := events(told); !slices.Equal(e, []string{"status.updated"}) {
				t.Errorf("events %v", e)
			}
		})
	}
}

// logged collects what is logged until the test ends.
func logged(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	t.Cleanup(func() { zlog.Logger = old })
	return &buf
}

// An agent added by its own command reports its program, and its task names
// it so; its session has the id it was added under.
func TestTake_AnAgentThatReportsAnotherName(t *testing.T) {
	const session = 77
	named := func() *fake {
		f := busyAgent()
		f.task.ChosenAgent, f.named, f.started = "npx", true, session
		f.byID, f.sessions = []entity.SessionView{{ID: "s1", Agent: "codex-acp"}, {ID: id(session), Agent: "my-agent"}}, nil
		return f
	}
	f := named()
	if got, taken := forker(f).Take(context.Background(), userID, f.task, true); !taken || got.WorkspaceID != newFork {
		t.Errorf("Take = %+v, %v; want it in the fork", got, taken)
	}
	wantSteps(t, f, "check "+id(parentID)+" "+id(session), "fork "+id(parentID), "launch "+id(newFork)+" "+id(session), "move")
	<-f.offered

	for name, change := range map[string]func(*fake){
		"its session has ended":     func(f *fake) { f.byID = f.byID[:1] },
		"the sessions are not read": func(f *fake) { f.allErr = errDown },
	} {
		t.Run(name, func(t *testing.T) {
			f := named()
			change(f)
			if got, taken := forker(f).Take(context.Background(), userID, f.task, true); !taken || got.Status != "notstarted" {
				t.Errorf("Take = %+v, %v; want it queued", got, taken)
			}
			wantSteps(t, f, "status notstarted")
		})
	}
}

// No fork is made in silence.
func TestTake_SaysWhyThereIsNoFork(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fake)
		want   string
	}{
		"no session":        {func(f *fake) { f.sessions, f.named = nil, true }, errNoSession.Error()},
		"its agent is gone": {func(f *fake) { f.sessions = nil }, "its agent is not here"},
		"sessions not read": {func(f *fake) { f.sessionsErr, f.named = errDown, true }, errDown.Error()},
		"a fork cannot run": {func(f *fake) { f.checkErr = errDown }, errDown.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			f := busyAgent()
			tc.change(f)
			log := logged(t)
			forker(f).Take(context.Background(), userID, f.task, true)
			if got := log.String(); !strings.Contains(got, "no fork for the task") || !strings.Contains(got, tc.want) || !strings.Contains(got, `"agent":"claude-code"`) {
				t.Errorf("logged %q, want why: %q", got, tc.want)
			}
		})
	}
}

// Neither forked nor queued, the message is pushed rather than lost.
func TestTake_PushesWhenItCannotQueue(t *testing.T) {
	f := busyAgent()
	f.checkErr, f.statusErr = errDown, errDown
	if got, taken := forker(f).Take(context.Background(), userID, f.task, true); taken || got.Status != "ongoing" {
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
