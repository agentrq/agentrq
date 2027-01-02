// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package autofork gives a task a person wrote in a fork of its own when its
// agent is busy with another: an agent works on one task at a time, and a
// message pushed into another's turn confuses both.
package autofork

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	// A fork's first launch checks a whole repository out.
	defaultReadyWait = 15 * time.Minute
	defaultReadyPoll = 2 * time.Second
	// Claude Code drops what is pushed just as its stream opens.
	defaultSettle = 3 * time.Second

	// The person's page waits 30 seconds for its answer, and a write to a
	// machine that hangs takes 10 of them.
	defaultForkLimit = 10 * time.Second
	writeLimit       = 3 * time.Second
	followMargin     = 10 * time.Second

	defaultRemember  = time.Minute
	undoTries        = 10
	defaultUndoPause = time.Minute

	// Well past the longest a fork is without its task while it is made.
	leftAfter = 2 * time.Minute
)

// err is an error known by its text alone.
type err string

func (e err) Error() string { return string(e) }

const errNoSession err = "no machine runs a session of the task's agent"

type (
	// Crud is the part of crud.Controller an automatic fork uses.
	Crud interface {
		GetTask(ctx context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error)
		ListTasks(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error)
		GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
		ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error)
		ForkWorkspace(ctx context.Context, req entity.ForkWorkspaceRequest) (*entity.ForkWorkspaceResponse, error)
		ForksWithoutTheirTask(ctx context.Context, before time.Time) ([]entity.Workspace, error)
		MoveTask(ctx context.Context, req entity.MoveTaskRequest) (*entity.MoveTaskResponse, error)
		UpdateTaskStatus(ctx context.Context, req entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error)
	}

	// Launcher is agentlaunch.Launcher.
	Launcher interface {
		CheckInFork(ctx context.Context, userID, parentID string, s entity.SessionView) error
		LaunchInFork(ctx context.Context, userID, forkID string, s entity.SessionView) (*entity.CreateSessionResponse, error)
	}

	// Merger is forkmerge.Merger: it takes back a fork that came to nothing.
	Merger interface {
		Merge(ctx context.Context, rq entity.MergeForkRequest) (*entity.MergeForkResponse, error)
	}

	// Servers is the workspaces' MCP servers.
	Servers interface {
		IsAgentConnected(workspaceID int64) bool
		IsAgentConnectedAs(workspaceID int64, agent string) bool
		MachineSessionOf(workspaceID int64, agent string) int64
		HasRoomFor(ctx context.Context, workspaceID int64, userID string, taskID int64) bool
		OfferNextTask(ctx context.Context, workspaceID int64, userID string)
		CloseMovedTurn(ctx context.Context, from, to int64, userID string, t *agentlink.CutTurn)
		HoldTask(workspaceID int64, userID string, taskID int64) (release func())
	}

	// Forker makes the forks. The waits default when zero.
	//
	// What it knows of tasks on their way is this process's: one server has an
	// account's requests, its agents and its machines at a time, in a cluster too.
	Forker struct {
		Crud     Crud
		Launcher Launcher
		Merger   Merger
		Servers  Servers
		Bus      *eventbus.Bus
		// View is the live events' view of a task.
		View func(entity.Task) any

		ReadyWait, ReadyPoll, Settle time.Duration
		// ForkLimit is how long the person's request waits for a fork.
		ForkLimit time.Duration
		// UndoPause is between two tries to take a fork back.
		UndoPause time.Duration
		// Remember is how long a fork made is known of, for a message stored
		// while it was made.
		Remember time.Duration

		mu    sync.Mutex
		tasks map[int64]*visit
	}

	// visit is a task somebody writes in.
	visit struct {
		arriving int           // messages being stored
		run      *run          // the last Take that resumed it, nil for none lately
		changed  chan struct{} // closed at each change of these
	}

	// run is one Take of a resumed task; task and taken are set once done closes.
	run struct {
		done  chan struct{}
		task  entity.Task
		taken bool
	}
)

// Arriving says that a message to the task is about to be stored. Call it
// before, and what it returns once Take has answered, or ahead of Take for a
// message that did not resume the task: two sent at once would otherwise pass
// each other between the store and Take.
func (f *Forker) Arriving(taskID int64) (arrived func()) {
	if f == nil {
		return func() {}
	}
	f.change(taskID, func(v *visit) { v.arriving++ })
	return sync.OnceFunc(func() { f.change(taskID, func(v *visit) { v.arriving-- }) })
}

// Take finds the task a person's message just resumed an agent that is free
// for it, when its own is busy with another task: the same agent, in a new
// fork on the same machine. Where none can run, the task waits its turn in its
// workspace. A message that resumed nothing goes along with one that did, or
// waits with its queued task. It reports whether the message goes with the
// task, so that the caller pushes nothing, and the task as it is now.
func (f *Forker) Take(ctx context.Context, userID string, t entity.Task, resumed bool) (got entity.Task, taken bool) {
	if f == nil || t.Assignee != "agent" {
		return t, false
	}
	// Half of it done is worse than who asked having gone.
	ctx = context.WithoutCancel(ctx)
	if resumed && t.Status == "ongoing" {
		if r := f.claim(t.ID); r != nil {
			got = t
			defer func() { f.finish(t.ID, r, got, taken) }()
			// Nor may the server hand over what waits on it meanwhile.
			defer f.Servers.HoldTask(t.WorkspaceID, userID, t.ID)()
			return f.give(ctx, userID, t)
		}
	}
	return f.follow(ctx, userID, t)
}

// follow is Take for a message to a task another message resumed, or that is
// queued.
func (f *Forker) follow(ctx context.Context, userID string, t entity.Task) (entity.Task, bool) {
	wait, cancel := context.WithTimeout(ctx, f.forkLimit()+followMargin)
	defer cancel()
	if r, over := f.another(wait, t.ID); !over {
		return t, true // it is stored, and goes along
	} else if r != nil {
		now, err := f.Crud.GetTask(ctx, entity.GetTaskRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, UserID: userID})
		switch {
		case errors.Is(err, base.ErrNotFound) && r.taken:
			return r.task, true
		case errors.Is(err, base.ErrNotFound):
			return t, true
		case err == nil:
			t = now.Task
		}
	}
	// Offered whole once it is its turn.
	return t, t.Status == "notstarted" && !f.Servers.HasRoomFor(ctx, t.WorkspaceID, userID, t.ID)
}

// give is Take for the message that resumed the task.
func (f *Forker) give(ctx context.Context, userID string, t entity.Task) (entity.Task, bool) {
	limited, cancel := context.WithTimeout(ctx, f.forkLimit())
	defer cancel()
	// Another message may have moved it since this one was stored.
	now, err := f.Crud.GetTask(limited, entity.GetTaskRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, UserID: userID})
	if errors.Is(err, base.ErrNotFound) {
		return t, true
	}
	if err != nil || now.Task.Status != "ongoing" || !f.busy(limited, userID, t) {
		return t, false
	}
	t = now.Task

	log := zlog.With().Int64("task_id", t.ID).Int64("workspace_id", t.WorkspaceID).Str("agent", t.ChosenAgent).Logger()
	session, err := f.session(limited, userID, t)
	if err != nil && t.ChosenAgent != "" && !f.Servers.IsAgentConnectedAs(t.WorkspaceID, t.ChosenAgent) {
		// Its agent is gone, and queued it would wait for that one for good:
		// the push gives an ongoing task to one still here.
		log.Warn().Err(err).Msg("[autofork] no fork for the task: its agent is not here, so another has the message")
		return t, false
	}
	if err == nil {
		var moved entity.Task
		if moved, err = f.fork(ctx, limited, userID, t, session); err == nil {
			return moved, true
		}
	}
	log.Warn().Err(err).Msg("[autofork] no fork for the task: it waits its turn")
	return f.queue(ctx, userID, t)
}

// busy reports whether the task's agent is on another task.
func (f *Forker) busy(ctx context.Context, userID string, t entity.Task) bool {
	rs, err := f.Crud.ListTasks(ctx, entity.ListTasksRequest{
		WorkspaceID: t.WorkspaceID, UserID: userID, Assignee: "agent", Status: []string{"ongoing"}, Limit: 2,
	})
	if err != nil || !slices.ContainsFunc(rs.Tasks, func(o entity.Task) bool { return o.ID != t.ID }) {
		return false
	}
	return !f.Servers.HasRoomFor(ctx, t.WorkspaceID, userID, t.ID)
}

// session is the running session of the task's agent, or of the workspace's
// newest for a task that names none. The task may name its agent as it reports
// itself, which is not always what its session calls it.
func (f *Forker) session(ctx context.Context, userID string, t entity.Task) (entity.SessionView, error) {
	rq := entity.ActiveSessionRequest{UserID: userID, WorkspaceID: monoflake.ID(t.WorkspaceID).String(), Agent: t.ChosenAgent}
	rs, err := f.Crud.ActiveSessionsForWorkspace(ctx, rq)
	if err != nil {
		return entity.SessionView{}, err
	}
	if len(rs.Sessions) > 0 {
		return rs.Sessions[0], nil
	}
	if started := f.Servers.MachineSessionOf(t.WorkspaceID, t.ChosenAgent); t.ChosenAgent != "" && started != 0 {
		rq.Agent = ""
		if rs, err = f.Crud.ActiveSessionsForWorkspace(ctx, rq); err != nil {
			return entity.SessionView{}, err
		}
		for _, s := range rs.Sessions {
			if s.ID == monoflake.ID(started).String() {
				return s, nil
			}
		}
	}
	return entity.SessionView{}, errNoSession
}

// fork makes the fork, starts the agent and moves the task, in that order: a
// launch that is refused must not leave the task where no agent runs. Only what
// comes before the move is limited: the move is to be over, one way or the other.
func (f *Forker) fork(ctx, limited context.Context, userID string, t entity.Task, s entity.SessionView) (entity.Task, error) {
	ws, err := f.Crud.GetWorkspace(limited, entity.GetWorkspaceRequest{ID: t.WorkspaceID, UserID: userID})
	if err != nil {
		return t, err
	}
	parentID := ws.Workspace.ID
	if ws.Workspace.ForkOfID != 0 {
		parentID = ws.Workspace.ForkOfID // a fork cannot be forked
	}
	if err := f.Launcher.CheckInFork(limited, userID, monoflake.ID(parentID).String(), s); err != nil {
		return t, err
	}
	made, err := f.Crud.ForkWorkspace(limited, entity.ForkWorkspaceRequest{UserID: userID, WorkspaceID: parentID, Name: crud.KebabName(t.Title), AwaitsTask: true})
	if err != nil {
		return t, err
	}
	forkID := made.Workspace.ID
	undo := func() { recovery.Go("autofork: taking a fork back", func() { f.undo(ctx, userID, forkID) }) }
	if _, err := f.Launcher.LaunchInFork(limited, userID, monoflake.ID(forkID).String(), s); err != nil {
		undo()
		return t, err
	}
	moving, cancel := context.WithTimeout(ctx, writeLimit)
	defer cancel()
	rs, err := f.Crud.MoveTask(moving, entity.MoveTaskRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, DestinationWorkspaceID: forkID, UserID: userID})
	if err != nil {
		// It may have failed past the move itself.
		reading, cancel := context.WithTimeout(ctx, writeLimit)
		defer cancel()
		there, lost := f.Crud.GetTask(reading, entity.GetTaskRequest{WorkspaceID: forkID, TaskID: t.ID, UserID: userID})
		if lost != nil {
			undo()
			return t, err
		}
		zlog.Error().Err(err).Int64("task_id", t.ID).Int64("workspace_id", forkID).Msg("[autofork] the task moved, but not all that goes with it")
		rs = &entity.MoveTaskResponse{Task: there.Task}
	}
	f.Servers.CloseMovedTurn(ctx, t.WorkspaceID, forkID, userID, rs.LeftTurn)

	// It leaves one workspace and appears in the other, as in any move.
	f.Bus.Publish(t.WorkspaceID, userID, eventbus.Event{
		Type:    "task.deleted",
		Payload: map[string]string{"id": monoflake.ID(t.ID).String(), "workspaceId": monoflake.ID(t.WorkspaceID).String()},
	})
	f.Bus.Publish(forkID, userID, eventbus.Event{Type: "task.created", Payload: f.View(rs.Task)})

	recovery.Go("autofork: offering the task to the fork's agent", func() { f.offerOnceReady(ctx, userID, forkID) })
	return rs.Task, nil
}

// undo takes back a fork that came to nothing, with its folder, which nothing
// else would find again. Its agent may still be checking the repository out,
// and is not stopped until it has.
func (f *Forker) undo(ctx context.Context, userID string, forkID int64) {
	pause := f.UndoPause
	if pause == 0 {
		pause = defaultUndoPause
	}
	for left := undoTries; ; left-- {
		// The last one leaves the folder: its machine may be away.
		_, err := f.Merger.Merge(ctx, entity.MergeForkRequest{UserID: userID, WorkspaceID: forkID, DeleteFolder: left > 1})
		if err == nil || errors.Is(err, base.ErrNotFound) { // TakeBackLeft was first
			return
		}
		if left == 1 {
			zlog.Warn().Err(err).Int64("workspace_id", forkID).Msg("[autofork] a fork made for a task is left empty")
			return
		}
		time.Sleep(pause)
	}
}

// TakeBackLeft takes back the forks that never got their task, as when the
// server was killed while it made them. One whose machine is away stays until
// that is back: nothing else would find its agent and folder again.
func (f *Forker) TakeBackLeft(ctx context.Context) {
	forks, err := f.Crud.ForksWithoutTheirTask(ctx, time.Now().Add(-leftAfter))
	if err != nil {
		zlog.Warn().Err(err).Msg("[autofork] could not look for forks left empty")
		return
	}
	for _, w := range forks {
		if ctx.Err() != nil {
			return
		}
		log := zlog.With().Int64("workspace_id", w.ID).Logger()
		// Half a merge would leave the folder with nothing that names it.
		rq := entity.MergeForkRequest{UserID: monoflake.ID(w.UserID).String(), WorkspaceID: w.ID, DeleteFolder: true}
		switch _, err := f.Merger.Merge(context.WithoutCancel(ctx), rq); {
		case err == nil:
			log.Info().Msg("[autofork] took back a fork that never got its task")
		case !errors.Is(err, base.ErrNotFound): // else another server was first
			log.Debug().Err(err).Msg("[autofork] a fork that never got its task is not taken back yet")
		}
	}
}

// offerOnceReady gives the fork's agent its task as it connects. The queue
// offers it too, but only at its next tick, and after a restart of the server.
func (f *Forker) offerOnceReady(ctx context.Context, userID string, forkID int64) {
	wait, poll, settle := f.ReadyWait, f.ReadyPoll, f.Settle
	if wait == 0 {
		wait, poll, settle = defaultReadyWait, defaultReadyPoll, defaultSettle
	}
	for deadline := time.Now().Add(wait); !f.Servers.IsAgentConnected(forkID); time.Sleep(poll) {
		if time.Now().After(deadline) {
			return
		}
	}
	time.Sleep(settle)
	f.Servers.OfferNextTask(ctx, forkID, userID)
}

// queue puts the task back among those not started, which are offered one at a
// time. One somebody has closed or deleted meanwhile stays as it is.
func (f *Forker) queue(ctx context.Context, userID string, t entity.Task) (entity.Task, bool) {
	ctx, cancel := context.WithTimeout(entity.WithStatusFrom(ctx, "ongoing"), writeLimit)
	defer cancel()
	rs, err := f.Crud.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, Status: "notstarted", UserID: userID})
	if errors.Is(err, base.ErrNotFound) {
		return t, true
	}
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("[autofork] could not queue the task: its busy agent is told")
		return t, false
	}
	t.Status = rs.Task.Status // the write's answer has no messages
	f.Bus.Publish(t.WorkspaceID, userID, eventbus.Event{Type: "status.updated", Payload: f.View(rs.Task)})
	return t, true
}

func (f *Forker) forkLimit() time.Duration {
	if f.ForkLimit == 0 {
		return defaultForkLimit
	}
	return f.ForkLimit
}

// change changes what is known of a task, and wakes who waits for that.
func (f *Forker) change(taskID int64, fn func(*visit)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.tasks[taskID]
	if v == nil {
		v = &visit{changed: make(chan struct{})}
		if f.tasks == nil {
			f.tasks = map[int64]*visit{}
		}
		f.tasks[taskID] = v
	}
	fn(v)
	close(v.changed)
	v.changed = make(chan struct{})
	if v.arriving == 0 && v.run == nil {
		delete(f.tasks, taskID)
	}
}

// claim starts a run for the task, nil while another is at it.
func (f *Forker) claim(taskID int64) (r *run) {
	f.change(taskID, func(v *visit) {
		if v.run != nil && !v.run.over() {
			return
		}
		r = &run{done: make(chan struct{})}
		v.run = r
	})
	return r
}

// finish ends a run. It is remembered a while for the messages stored during
// it, whose Take comes after.
func (f *Forker) finish(taskID int64, r *run, t entity.Task, taken bool) {
	r.task, r.taken = t, taken
	close(r.done)
	keep := f.Remember
	if keep == 0 {
		keep = defaultRemember
	}
	time.AfterFunc(keep, func() {
		defer recovery.Log("autofork: forgetting a fork made")
		f.change(taskID, func(v *visit) {
			if v.run == r {
				v.run = nil
			}
		})
	})
}

// another is the task's latest run once it is over, nil for none lately. It
// waits for one under way, and for messages being stored, which may start one:
// not over when ctx ends first.
func (f *Forker) another(ctx context.Context, taskID int64) (r *run, over bool) {
	for {
		f.mu.Lock()
		v := f.tasks[taskID]
		if v == nil {
			f.mu.Unlock()
			return nil, true
		}
		r, changed, arriving := v.run, v.changed, v.arriving
		f.mu.Unlock()
		switch {
		case r != nil && !r.over():
			changed = r.done
		case arriving == 0:
			return r, true
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, false
		}
	}
}

func (r *run) over() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}
