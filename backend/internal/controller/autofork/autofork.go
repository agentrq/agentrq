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
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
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
)

type (
	// Crud is the part of crud.Controller an automatic fork uses.
	Crud interface {
		GetTask(ctx context.Context, req entity.GetTaskRequest) (*entity.GetTaskResponse, error)
		ListTasks(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error)
		GetWorkspace(ctx context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error)
		ActiveSessionsForWorkspace(ctx context.Context, req entity.ActiveSessionRequest) (*entity.ActiveSessionsResponse, error)
		ForkWorkspace(ctx context.Context, req entity.ForkWorkspaceRequest) (*entity.ForkWorkspaceResponse, error)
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
		HasRoomFor(ctx context.Context, workspaceID int64, userID string, taskID int64) bool
		OfferNextTask(ctx context.Context, workspaceID int64, userID string)
		CloseMovedTurn(ctx context.Context, from, to int64, userID string, t *agentlink.CutTurn)
	}

	// Forker makes the forks. The waits default when zero.
	Forker struct {
		Crud     Crud
		Launcher Launcher
		Merger   Merger
		Servers  Servers
		Bus      *eventbus.Bus

		ReadyWait, ReadyPoll, Settle time.Duration

		mu     sync.Mutex
		taking map[int64]struct{} // tasks on their way
	}
)

// Take finds the task a person's message just resumed an agent that is free
// for it, when its own is busy with another task: the same agent, in a new
// fork on the same machine. Where none can run, the task waits its turn in its
// workspace. It reports whether it did either, and the task as it is now; the
// caller then pushes nothing, as the message goes with the task.
func (f *Forker) Take(ctx context.Context, userID string, t entity.Task) (entity.Task, bool) {
	if f == nil || t.Assignee != "agent" || t.Status != "ongoing" {
		return t, false
	}
	// Half of it done is worse than who asked having gone.
	ctx = context.WithoutCancel(ctx)
	if !f.claim(t.ID) {
		return t, true // another message's, which takes this one along
	}
	defer f.release(t.ID)

	// Another message may have moved it since this one was stored.
	now, err := f.Crud.GetTask(ctx, entity.GetTaskRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, UserID: userID})
	if errors.Is(err, base.ErrNotFound) {
		return t, true
	}
	if err != nil || now.Task.Status != "ongoing" || !f.busy(ctx, userID, t) {
		return t, false
	}
	t = now.Task

	session, ok := f.session(ctx, userID, t)
	if !ok && t.ChosenAgent != "" && !f.Servers.IsAgentConnectedAs(t.WorkspaceID, t.ChosenAgent) {
		// Its agent is gone, and queued it would wait for that one for good:
		// the push gives an ongoing task to one still here.
		return t, false
	}
	if ok {
		moved, err := f.fork(ctx, userID, t, session)
		if err == nil {
			return moved, true
		}
		zlog.Warn().Err(err).Int64("task_id", t.ID).Int64("workspace_id", t.WorkspaceID).
			Msg("[autofork] no fork for the task: it waits its turn")
	}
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
// newest for a task that names none.
func (f *Forker) session(ctx context.Context, userID string, t entity.Task) (entity.SessionView, bool) {
	rs, err := f.Crud.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID: userID, WorkspaceID: monoflake.ID(t.WorkspaceID).String(), Agent: t.ChosenAgent,
	})
	if err != nil || len(rs.Sessions) == 0 {
		return entity.SessionView{}, false
	}
	return rs.Sessions[0], true
}

// fork makes the fork, starts the agent and moves the task, in that order: a
// launch that is refused must not leave the task where no agent runs.
func (f *Forker) fork(ctx context.Context, userID string, t entity.Task, s entity.SessionView) (entity.Task, error) {
	ws, err := f.Crud.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: t.WorkspaceID, UserID: userID})
	if err != nil {
		return t, err
	}
	parentID := ws.Workspace.ID
	if ws.Workspace.ForkOfID != 0 {
		parentID = ws.Workspace.ForkOfID // a fork cannot be forked
	}
	if err := f.Launcher.CheckInFork(ctx, userID, monoflake.ID(parentID).String(), s); err != nil {
		return t, err
	}
	made, err := f.Crud.ForkWorkspace(ctx, entity.ForkWorkspaceRequest{UserID: userID, WorkspaceID: parentID, Name: crud.KebabName(t.Title)})
	if err != nil {
		return t, err
	}
	forkID := made.Workspace.ID
	undo := func() {
		if _, err := f.Merger.Merge(ctx, entity.MergeForkRequest{UserID: userID, WorkspaceID: forkID}); err != nil {
			zlog.Warn().Err(err).Int64("workspace_id", forkID).Msg("[autofork] a fork made for a task is left empty")
		}
	}
	if _, err := f.Launcher.LaunchInFork(ctx, userID, monoflake.ID(forkID).String(), s); err != nil {
		undo()
		return t, err
	}
	rs, err := f.Crud.MoveTask(ctx, entity.MoveTaskRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, DestinationWorkspaceID: forkID, UserID: userID})
	if err != nil {
		undo()
		return t, err
	}
	f.Servers.CloseMovedTurn(ctx, t.WorkspaceID, forkID, userID, rs.LeftTurn)

	// It leaves one workspace and appears in the other, as in any move.
	f.Bus.Publish(t.WorkspaceID, userID, eventbus.Event{
		Type:    "task.deleted",
		Payload: map[string]string{"id": monoflake.ID(t.ID).String(), "workspaceId": monoflake.ID(t.WorkspaceID).String()},
	})
	f.Bus.Publish(forkID, userID, eventbus.Event{Type: "task.created", Payload: mapper.FromEntityTaskToView(rs.Task)})

	recovery.Go("autofork: offering the task to the fork's agent", func() { f.offerOnceReady(ctx, userID, forkID) })
	return rs.Task, nil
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
// time.
func (f *Forker) queue(ctx context.Context, userID string, t entity.Task) (entity.Task, bool) {
	rs, err := f.Crud.UpdateTaskStatus(ctx, entity.UpdateTaskStatusRequest{WorkspaceID: t.WorkspaceID, TaskID: t.ID, Status: "notstarted", UserID: userID})
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", t.ID).Msg("[autofork] could not queue the task: its busy agent is told")
		return t, false
	}
	t.Status = rs.Task.Status // the write's answer has no messages
	f.Bus.Publish(t.WorkspaceID, userID, eventbus.Event{Type: "status.updated", Payload: mapper.FromEntityTaskToView(rs.Task)})
	return t, true
}

func (f *Forker) claim(taskID int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, taken := f.taking[taskID]; taken {
		return false
	}
	if f.taking == nil {
		f.taking = map[int64]struct{}{}
	}
	f.taking[taskID] = struct{}{}
	return true
}

func (f *Forker) release(taskID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.taking, taskID)
}
