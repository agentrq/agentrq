// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package agenttask is a workspace's tasks as its agent changes them over
// MCP. Its rules are not all a person's: no task is held to one ongoing, no
// rate limit applies, and every change is put down to the agent.
package agenttask

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// Writers is the part of the crud controller that names the agent, model
// and reasoning level behind each of a task's replies.
type Writers interface {
	MessageWriters(ctx context.Context, msgs []model.Message) (map[int64]entity.TaskAgent, error)
}

// Deps is what every workspace's controller shares.
type Deps struct {
	Repo   base.Repository
	PubSub pubsub.Service
	Bus    *eventbus.Bus
	IDs    idgen.Service
	// Writers names the agent behind each reply in the task the page is
	// sent; nil leaves them unnamed.
	Writers Writers
	// Names files the names a task's agent session runs on.
	Names Names
	// Messages hears each message the agent saves on a task, for the
	// add-ons that are on; nil hears none.
	Messages func(ctx context.Context, m addon.Message)
}

// heard tells the add-ons of message m, saved on task t.
func (c Controller) heard(ctx context.Context, t model.Task, m model.Message) {
	if c.Messages != nil {
		c.Messages(ctx, modelMapper.FromMessageModelToAddOnMessage(ctx, t, m))
	}
}

// Controller is one workspace's tasks, as its agent changes them.
type Controller struct {
	Deps
	workspaceID int64
	owner       string
	// started is the workspace as it was read when its server started, for
	// when it cannot be read again.
	started model.Workspace
}

// New is workspaceID's controller, for the workspace owned by owner.
func New(d Deps, workspaceID int64, owner string, started model.Workspace) Controller {
	return Controller{Deps: d, workspaceID: workspaceID, owner: owner, started: started}
}

func (c Controller) uid() int64 { return monoflake.IDFromBase62(c.owner).Int64() }

// CreateTask stores a task the agent created and announces it. A failure that
// may have stored it all the same is an entity.MayBeStoredError.
func (c Controller) CreateTask(ctx context.Context, task entity.Task) (entity.Task, error) {
	if !ValidAssignee(task.Assignee) {
		return entity.Task{}, entity.ErrInvalidAssignee
	}
	blockers, err := CheckBlockers(ctx, c.Repo, task, c.workspaceID, task.BlockerTaskIDs)
	if err != nil {
		return entity.Task{}, err
	}
	task.BlockerTaskIDs = blockers
	row := c.withDefaults(ctx, modelMapper.FromTaskEntityToTaskModel(task))
	res, err := c.Repo.CreateTask(ctx, row)
	if err != nil {
		if gone := c.Repo.CheckTaskOwner(context.WithoutCancel(ctx), row.ID, c.uid()); !errors.Is(gone, entity.ErrNotFound) {
			err = entity.MayBeStoredError{Err: err}
		}
	} else {
		if res.AllowAllCommands {
			c.audited(ctx, audit.WorkspaceTaskAllowAllUpdate, res.ID).Bool("allow_all", true).Msg("task created with allow-all")
		}
		c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
			PubSubID: entity.PubSubTopicCRUD,
			Event: entity.CRUDEvent{
				Action:       entity.ActionTaskCreate,
				WorkspaceID:  c.workspaceID,
				UserID:       c.uid(),
				ResourceType: entity.ResourceTask,
				ResourceID:   res.ID,
				Actor:        entity.ActorAgent,
				Origin:       entity.OriginMCP,
			},
		})
		if len(blockers) > 0 {
			c.blockersChanged(res.ID)
		}
	}
	return modelMapper.FromTaskModelToTaskEntity(res), err
}

// withDefaults gives a task the agent creates what the CRUD controller gives
// every other task, since this path does not go through it. The workspace is
// read again because the server outlives edits to it; the copy read when the
// server started is used if that read fails.
func (c Controller) withDefaults(ctx context.Context, task model.Task) model.Task {
	workspace, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		workspace = c.started
	}
	task.CronDueAt = schedule.DueAt(task.CronSchedule, task.CreatedAt)
	task.AllowAllCommands = workspace.AllowAllCommands
	// Unlike allowAllCommands above, an explicit true from the tool is kept:
	// asking for a clean context is a per-task decision, and the workspace
	// setting is only the default for callers that said nothing.
	if !task.ClearContext {
		task.ClearContext = workspace.ClearContextDefault
	}
	return task
}

// GetTask is one of the workspace's tasks, with its thread.
func (c Controller) GetTask(ctx context.Context, taskID int64) (entity.Task, error) {
	m, err := c.Repo.GetTask(ctx, c.workspaceID, taskID, c.uid())
	return modelMapper.FromTaskModelToTaskEntity(m), err
}

// GetTaskRow is GetTask without the thread, for a check every tool call makes.
func (c Controller) GetTaskRow(ctx context.Context, taskID int64) (entity.Task, error) {
	m, err := c.Repo.GetTaskRow(ctx, c.workspaceID, taskID, c.uid())
	return modelMapper.FromTaskModelToTaskEntity(m), err
}

// Closings is how often a task was completed or rejected after a time.
func (c Controller) Closings(ctx context.Context, taskID int64, since time.Time) (int, error) {
	rows, err := c.Repo.ListTaskStateTransitions(ctx, taskID)
	n := 0
	for _, r := range rows {
		if r.CreatedAt.After(since) && (r.ToState == model.TaskStateCompleted || r.ToState == model.TaskStateRejected) {
			n++
		}
	}
	return n, err
}

// Taken is the closing that took a task from its agent, and the status it
// closed it with, 0 for none: the task is completed or rejected, by other than
// an agent of this workspace. One of the account's that is not in this
// workspace is "moved", and taken by takenByMove's rule.
func (c Controller) Taken(ctx context.Context, taskID int64) (int64, string, error) {
	t, err := c.Repo.GetTaskRow(ctx, c.workspaceID, taskID, c.uid())
	if errors.Is(err, base.ErrNotFound) {
		// One deleted is not the account's in any workspace.
		switch owned := c.Repo.CheckTaskOwner(ctx, taskID, c.uid()); {
		case owned == nil:
			return c.takenByMove(ctx, taskID)
		case !errors.Is(owned, base.ErrNotFound):
			return 0, "", owned
		}
	}
	if err != nil || t.Status != "completed" && t.Status != "rejected" {
		return 0, "", err
	}
	rows, err := c.Repo.ListTaskStateTransitions(ctx, taskID)
	if err != nil {
		return 0, "", err
	}
	// The last one written: each server stamps the time with its own clock.
	var last model.TaskStateTransition
	for _, r := range rows {
		if r.ID > last.ID && (r.ToState == model.TaskStateCompleted || r.ToState == model.TaskStateRejected) {
			last = r
		}
	}
	if last.ID == 0 || last.ByWorkspaceID == c.workspaceID {
		return 0, "", nil
	}
	return last.ID, t.Status, nil
}

// takenByMove is Taken for a task moved out of the workspace. One that its
// agent there had closed took nothing from that agent: no closing.
func (c Controller) takenByMove(ctx context.Context, taskID int64) (int64, string, error) {
	rows, err := c.Repo.ListTaskStateTransitions(ctx, taskID)
	if err != nil {
		return 0, "", err
	}
	var last model.TaskStateTransition
	for _, r := range rows {
		if r.ID > last.ID {
			last = r
		}
	}
	// A move takes the history with it, so that agent's close reads as one of
	// the workspace the task is in.
	closed := last.ToState == model.TaskStateCompleted || last.ToState == model.TaskStateRejected
	if closed && last.ByWorkspaceID == last.WorkspaceID {
		return 0, entity.TakenMoved, nil
	}
	return 1, entity.TakenMoved, nil
}

// NextTask is the next task waiting for an agent going by names: one that
// names no agent, or names it. With no names, one that names none.
func (c Controller) NextTask(ctx context.Context, names []string) (entity.Task, error) {
	agentIDs := []int64{0}
	for _, name := range names {
		if name == "" {
			continue
		}
		if id := c.Names.AgentID(name); !slices.Contains(agentIDs, id) {
			agentIDs = append(agentIDs, id)
		}
	}
	m, err := c.Repo.GetNextTask(ctx, c.workspaceID, c.uid(), agentIDs)
	return modelMapper.FromTaskModelToTaskEntity(m), err
}

// ListTasks lists the workspace's tasks as filter asks.
func (c Controller) ListTasks(ctx context.Context, filter entity.AgentTaskFilter) ([]entity.Task, error) {
	rows, err := c.Repo.ListTasks(ctx, c.filter(filter), c.uid())
	if err != nil {
		return nil, err
	}
	return modelMapper.FromTaskModelsToTaskEntities(rows), nil
}

// InHand lists the tasks that a command asked for at asked by the workspace's
// agent, known by agentIDs, may be for: the open and not started ones here, and
// the account's changed since.
func (c Controller) InHand(ctx context.Context, agentIDs []int64, since, asked time.Time) ([]entity.TaskInHand, error) {
	rows, err := c.Repo.ListTasksInHand(ctx, c.workspaceID, c.uid(), agentIDs, since, asked)
	tasks := make([]entity.TaskInHand, len(rows))
	for i, t := range rows {
		tasks[i] = entity.TaskInHand{TakenUp: t.TakenUp, StartedSince: t.StartedSince, Task: entity.Task{ID: t.ID, WorkspaceID: t.WorkspaceID, ChosenAgentID: t.AgentID,
			Status: t.Status, Assignee: t.Assignee, AllowAllCommands: t.AllowAllCommands, UpdatedAt: t.UpdatedAt, GivenBackAt: t.GivenBackAt}}
	}
	return tasks, err
}

// CountTasks counts the workspace's tasks filter names.
func (c Controller) CountTasks(ctx context.Context, filter entity.AgentTaskFilter) (int64, error) {
	return c.Repo.CountTasks(ctx, c.filter(filter), c.uid())
}

func (c Controller) filter(f entity.AgentTaskFilter) base.TaskFilter {
	return base.TaskFilter{WorkspaceID: c.workspaceID, Status: f.Status, Assignee: f.Assignee, Limit: f.Limit, Ready: f.Ready}
}

// SetStatus is an agent's status change. The row only, like task: a save
// never needs the history (#921).
//
// No "Status updated to" message in the thread: the change is recorded as a
// state transition and shown in the task's timeline.
func (c Controller) SetStatus(ctx context.Context, taskID int64, status string) (entity.Task, error) {
	m, err := c.setStatus(ctx, taskID, status)
	return modelMapper.FromTaskModelToTaskEntity(m), err
}

// statusTries bounds the reads of a task that keeps changing under a write.
const statusTries = 3

// BlockAfterDeny is repository.BlockUntouchedTask for a task of the
// workspace's, announced when it was blocked.
func (c Controller) BlockAfterDeny(ctx context.Context, taskID int64, since time.Time, except []int64) (bool, error) {
	ctx = entity.WithAgentWorkspace(ctx, c.workspaceID)
	updated, blocked, err := c.Repo.BlockUntouchedTask(ctx, c.workspaceID, taskID, c.uid(), since, except)
	if blocked {
		c.publishStatus(entity.ActionTaskUpdate, updated)
	}
	return blocked, err
}

// EmptyMessageField is repository.EmptyMessageField for a task of the
// workspace's.
func (c Controller) EmptyMessageField(ctx context.Context, taskID, messageID int64, field string) error {
	return c.Repo.EmptyMessageField(ctx, c.workspaceID, taskID, c.uid(), messageID, field)
}

// publishStatus announces the agent's change of a task's status.
func (c Controller) publishStatus(action entity.Action, t model.Task) {
	c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			StatusChanged: t.StatusChanged,
			Action:        action,
			WorkspaceID:   c.workspaceID,
			UserID:        c.uid(),
			ResourceType:  entity.ResourceTask,
			ResourceID:    t.ID,
			Actor:         entity.ActorAgent,
			Origin:        entity.OriginMCP,
		},
	})
}

func (c Controller) setStatus(ctx context.Context, taskID int64, status string) (model.Task, error) {
	// The change is put down to the agent's workspace.
	ctx = entity.WithAgentWorkspace(ctx, c.workspaceID)
	uid := c.uid()
	var updated model.Task
	for try := 1; ; try++ {
		m, err := c.Repo.GetTaskRow(ctx, c.workspaceID, taskID, uid)
		if err != nil {
			return model.Task{}, err
		}
		if from := entity.GetStatusFrom(ctx); from != "" && m.Status != from {
			return m, nil
		}
		// The web's rule, before "unchanged": neither is a change to take.
		next, err := CheckStatusChange(m.Status, status)
		if err != nil {
			return model.Task{}, err
		}
		if m.Status == next {
			return m, nil
		}
		// Written only over the status ruled on: a person's answer given
		// meanwhile is read and ruled on in turn.
		m.IfStatus, m.Status = m.Status, next

		updated, err = c.Repo.UpdateTaskByAgent(ctx, m, "Status")
		if errors.Is(err, base.ErrVersionConflict) && try < statusTries {
			continue
		}
		// A task a person closed is theirs to reopen: moved by its agent, it would
		// no longer read as taken from it.
		var closed *base.TaskClosedError
		if errors.As(err, &closed) {
			// The server's own change is only from the status it names: read
			// again, the task has another and is left alone.
			if entity.GetStatusFrom(ctx) != "" && try < statusTries {
				continue
			}
			return model.Task{}, fmt.Errorf("the user %s this task, so only they can reopen it, as they do by writing in it", closed.Status)
		}
		if err != nil {
			return updated, err
		}
		break
	}
	if updated.Status == "completed" || updated.Status == "done" {
		c.publishStatus(entity.ActionTaskComplete, updated)
	}
	c.publishStatus(entity.ActionTaskUpdate, updated)
	// The waiting cards this closed: open pages and Slack are told of each.
	for _, id := range updated.ClosedCards {
		c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
			PubSubID: entity.PubSubTopicCRUD,
			Event: entity.CRUDEvent{
				Action:       entity.ActionMessageUpdate,
				WorkspaceID:  c.workspaceID,
				UserID:       uid,
				ResourceType: entity.ResourceMessage,
				ResourceID:   id,
				Actor:        entity.ActorAgent,
				Origin:       entity.OriginMCP,
			},
		})
	}
	return updated, nil
}

// UpdateBody replaces a not started task's body. Once an agent has
// taken a task up, its body is the brief it is working from, so a started
// task keeps it.
func (c Controller) UpdateBody(ctx context.Context, taskID int64, body string) (entity.Task, error) {
	ctx = entity.WithAgentWorkspace(ctx, c.workspaceID)
	m, err := c.task(ctx, taskID)
	if err != nil {
		return entity.Task{}, err
	}
	if m.Status != "notstarted" {
		return entity.Task{}, fmt.Errorf("%w; this one is %s", entity.ErrTaskStarted, m.Status)
	}
	m.Body = body
	updated, err := c.Repo.UpdateTask(ctx, m, "Body")
	if err != nil {
		return entity.Task{}, err
	}
	c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskUpdate,
			WorkspaceID:  c.workspaceID,
			UserID:       c.uid(),
			ResourceType: entity.ResourceTask,
			ResourceID:   updated.ID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginMCP,
		},
	})
	return modelMapper.FromTaskModelToTaskEntity(updated), nil
}

// task reads a task the agent named, and refuses one outside the workspace
// its MCP server serves. Every write an agent makes against a task passes
// here first: the database only checks that the task exists, so without it
// one workspace's token could post into any task, in any workspace.
//
// The row only: it runs on every tool call, and a long run's task holds
// thousands of messages and tool calls (#921).
func (c Controller) task(ctx context.Context, taskID int64) (model.Task, error) {
	t, err := c.Repo.SystemGetTask(ctx, taskID)
	if err == nil && (t.WorkspaceID != c.workspaceID || t.UserID != c.uid()) {
		err = base.ErrNotFound
	}
	if errors.Is(err, base.ErrNotFound) {
		return model.Task{}, fmt.Errorf("task %s is not in this workspace", monoflake.ID(taskID).String())
	}
	return t, err
}

// taskView is the task as the page is sent it, each reply named.
func (c Controller) taskView(ctx context.Context, t model.Task) view.Task {
	v := mapper.FromTaskEntityToEventView(modelMapper.FromTaskModelToTaskEntity(t))
	NameMessages(ctx, c.Writers, t.Messages, v.Messages)
	return v
}

// publishTask puts the task on the workspace's stream, as the page reads it.
func (c Controller) publishTask(v view.Task) {
	c.Bus.Publish(c.workspaceID, c.owner, eventbus.Event{Type: "task.updated", Payload: v})
}

// NameMessages puts on each message's view the agent, model and reasoning
// level that wrote it; views is msgs mapped, in the same order. A failed
// lookup leaves them out, and the page keeps the names it already had.
func NameMessages(ctx context.Context, writers Writers, msgs []model.Message, views []view.Message) {
	if writers == nil {
		return
	}
	named, err := writers.MessageWriters(ctx, msgs)
	if err != nil {
		return
	}
	for i := range views {
		if w, ok := named[msgs[i].ID]; ok {
			views[i].Agent, views[i].AgentModel, views[i].AgentEffort = w.Name, w.Model, w.Effort
		}
	}
}
