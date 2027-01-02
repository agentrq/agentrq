// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package livestream puts the CRUD topic's events on the open pages' streams
// and tells the supervisor's listens of a task's change.
package livestream

import (
	"context"
	"errors"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agenttask"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// ForwardCRUDEvent puts a CRUD event on the open pages' streams, as the event
// the web app reacts to. It is the one way a change made by the supervisor's
// MCP, which has no stream of its own, reaches the screen.
func ForwardCRUDEvent(ctx context.Context, repo base.Repository, agents LastTaskAgents, bus *eventbus.Bus, ev entity.CRUDEvent) {
	if publishWorkspaceListChange(bus, ev) || publishPanoChange(bus, ev) {
		return
	}
	if ev.ResourceType != entity.ResourceTask && ev.ResourceType != entity.ResourceMessage {
		return
	}
	ws, err := repo.SystemGetWorkspace(ctx, ev.WorkspaceID)
	if err != nil {
		return
	}
	evt, _, err := TaskEvent(ctx, repo, agents, ev)
	if err != nil || evt.Type == "" {
		return
	}
	bus.Publish(ev.WorkspaceID, monoflake.ID(ws.UserID).String(), evt)
}

// TaskEvent is the event an open page of the task's owner is sent for ev,
// and the workspace the task is in now: a zero event when ev is no change
// of a task's a page shows. A deleted task's carries its id alone, as its
// row is gone. Otherwise the payload is the task as it is now, with its
// messages and the agent behind it; moved since the event, as a fork's
// merge moves one, its workspace is no longer the event's.
func TaskEvent(ctx context.Context, repo TaskReader, agents LastTaskAgents, ev entity.CRUDEvent) (eventbus.Event, int64, error) {
	var taskID int64
	var eventType, messageID string

	switch ev.ResourceType {
	case entity.ResourceTask:
		taskID = ev.ResourceID
		switch ev.Action {
		case entity.ActionTaskDelete:
			return eventbus.Event{
				Type:    "task.deleted",
				Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String(), "workspaceId": monoflake.ID(ev.WorkspaceID).String()},
			}, ev.WorkspaceID, nil
		case entity.ActionTaskCreate:
			eventType = "task.created"
		case entity.ActionTaskComplete:
			eventType = "status.updated"
		default:
			eventType = "task.updated"
		}
	case entity.ResourceMessage:
		if ev.Action != entity.ActionMessageCreate {
			return eventbus.Event{}, 0, nil
		}
		msg, err := repo.SystemGetMessage(ctx, ev.ResourceID)
		if err != nil {
			return eventbus.Event{}, 0, err
		}
		taskID, eventType, messageID = msg.TaskID, "reply.received", monoflake.ID(msg.ID).String()
	default:
		return eventbus.Event{}, 0, nil
	}

	t, err := taskEventPayload(ctx, repo, taskID)
	if err != nil {
		return eventbus.Event{}, 0, err
	}
	task := modelMapper.FromTaskModelToTaskEntity(t)
	task.WaitingOn = waitingOn(ctx, repo, task)
	v := mapper.FromTaskEntityToEventView(task)
	by := lastTaskAgent(ctx, agents, taskID)
	v.Agent, v.AgentModel, v.AgentEffort = by.Name, by.Model, by.Effort
	agenttask.NameMessages(ctx, agents, t.Messages, v.Messages)
	return eventbus.Event{Type: eventType, Payload: v, MessageID: messageID}, t.WorkspaceID, nil
}

// TaskReader is what TaskEvent reads of the repository.
type TaskReader interface {
	SystemGetTask(ctx context.Context, id int64) (model.Task, error)
	SystemGetMessage(ctx context.Context, id int64) (model.Message, error)
	ListMessages(ctx context.Context, taskID int64) ([]model.Message, error)
	CountOpenBlockers(ctx context.Context, taskIDs []int64) (map[int64]int, error)
}

// waitingOn is how many tasks t waits on that are not completed. A failed
// lookup leaves it out, and the page keeps the number it had.
func waitingOn(ctx context.Context, repo TaskReader, t entity.Task) *int {
	if !entity.MayWait(t.Status) {
		return nil
	}
	open, err := repo.CountOpenBlockers(ctx, []int64{t.ID})
	if err != nil {
		return nil
	}
	n := open[t.ID]
	return &n
}

// LastTaskAgents is the part of the crud controller that names the agent a
// task's card shows, and the one behind each of its replies.
type LastTaskAgents interface {
	LastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]entity.TaskAgent, error)
	MessageWriters(ctx context.Context, msgs []model.Message) (map[int64]entity.TaskAgent, error)
}

// lastTaskAgent names the agent behind the task's latest change made by one,
// so the card names an agent as soon as one picks the task up. A failed
// lookup leaves it out, and the page keeps the name it already had.
func lastTaskAgent(ctx context.Context, agents LastTaskAgents, taskID int64) entity.TaskAgent {
	if agents == nil {
		return entity.TaskAgent{}
	}
	names, err := agents.LastTaskAgents(ctx, []int64{taskID})
	if err != nil {
		return entity.TaskAgent{}
	}
	return names[taskID]
}

// workspacesChangedEvent tells the web app to read its workspace list again.
const workspacesChangedEvent = "workspaces.changed"

// publishWorkspaceListChange puts a workspace being added, changed or removed
// on its owner's stream, and reports whether ev was a workspace
// event at all. Without it a workspace created, forked or merged anywhere but
// the open tab — by the supervisor's MCP, say — shows only after a reload.
//
// The owner comes from the event, not the row: a deleted workspace has none.
// A fork emits a create as well as its fork create, so only the create is sent.
func publishWorkspaceListChange(bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceWorkspace {
		return false
	}
	switch ev.Action {
	// An update can archive or rename, which moves or removes the row too.
	case entity.ActionWorkspaceCreate, entity.ActionWorkspaceUpdate, entity.ActionWorkspaceDelete, entity.ActionWorkspaceForkMerge, entity.ActionWorkspaceResetID, entity.ActionWorkspaceMove:
		bus.Publish(0, monoflake.ID(ev.UserID).String(), eventbus.Event{
			Type:    workspacesChangedEvent,
			Payload: map[string]string{"workspaceId": monoflake.ID(ev.ResourceID).String()},
		})
	}
	return true
}

// panoChangedEvent tells an open Pano board to read the Pano again.
const panoChangedEvent = "pano.changed"

// publishPanoChange puts a Pano doc written, deleted, commented on or given
// attachments on its owner's stream, and reports whether ev was a Pano event.
// Agents write the Pano from other workspaces, so without it the board shows
// their docs only after a reload.
func publishPanoChange(bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourcePano {
		return false
	}
	bus.Publish(0, monoflake.ID(ev.UserID).String(), eventbus.Event{
		Type:    panoChangedEvent,
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String(), "action": ev.Action.String()},
	})
	return true
}

// panoTaskSyncer keeps the checklist items assigned to a task in step with it.
type panoTaskSyncer interface {
	SyncPanoTask(ctx context.Context, taskID int64) (int64, []int64, error)
}

// SyncPanoAssignees recounts the checklists of the Pano docs linked to a task
// when its status changes — by the person, the agent or the supervisor — and
// tells open boards, which read the new status from the task. The pubsub is in-process, so
// only the instance that changed the task writes the docs.
func SyncPanoAssignees(ctx context.Context, pano panoTaskSyncer, bus *eventbus.Bus, ev entity.CRUDEvent) {
	if ev.ResourceType != entity.ResourceTask || (ev.Action != entity.ActionTaskUpdate && ev.Action != entity.ActionTaskComplete) {
		return
	}
	uid, ids, err := pano.SyncPanoTask(ctx, ev.ResourceID)
	if err != nil && !errors.Is(err, base.ErrNotFound) {
		zlog.Warn().Err(err).Int64("task", ev.ResourceID).Msg("[pano] failed to sync an assigned task's status")
	}
	for _, id := range ids {
		bus.Publish(0, monoflake.ID(uid).String(), eventbus.Event{
			Type:    panoChangedEvent,
			Payload: map[string]string{"id": monoflake.ID(id).String(), "action": entity.ActionPanoUpdate.String()},
		})
	}
}

// publisher is the topic RefreshWaitingTasks publishes on.
type publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// RefreshWaitingTasks publishes a change of each unfinished task that waits on
// one whose status changed: what it waits on is counted from that status. On
// the topic and not on the pages' bus, or the add-ons would not hear of it. Not
// stored: nobody made a change to count.
func RefreshWaitingTasks(ctx context.Context, repo base.Repository, topic publisher, ev entity.CRUDEvent) {
	if ev.ResourceType != entity.ResourceTask || ev.Action != entity.ActionTaskUpdate || !ev.StatusChanged {
		return
	}
	waiting, err := repo.ListWaitingTasks(ctx, ev.ResourceID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task", ev.ResourceID).Msg("[livestream] failed to list the tasks waiting on a changed one")
	}
	for _, t := range waiting {
		_, _ = topic.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionTaskUpdate, WorkspaceID: t.WorkspaceID, UserID: t.UserID, ResourceType: entity.ResourceTask, ResourceID: t.ID,
			Actor: ev.Actor, Origin: ev.Origin, NotStored: true,
		}})
	}
}

// taskListeners are the supervisor's listens to tasks (coremcp.TaskListeners).
type taskListeners interface {
	Listening() bool
	TaskChanged(workspaceID, taskID, delegatedByWorkspaceID int64)
}

// NotifyTaskListeners tells the supervisor's listens that a task changed: the
// task itself, or a message in it, a question or permission request of its
// agent included. It reads nothing while nobody listens.
func NotifyTaskListeners(ctx context.Context, repo base.Repository, listeners taskListeners, ev entity.CRUDEvent) {
	if !listeners.Listening() {
		return
	}
	var taskID int64
	switch ev.ResourceType {
	case entity.ResourceTask:
		taskID = ev.ResourceID
	case entity.ResourceMessage:
		msg, err := repo.SystemGetMessage(ctx, ev.ResourceID)
		if err != nil {
			return
		}
		taskID = msg.TaskID
	default:
		return
	}
	// A deleted task is gone: its workspace comes from the event, and the
	// workspace that delegated it is no longer known.
	workspaceID, delegatedBy := ev.WorkspaceID, int64(0)
	if t, err := repo.SystemGetTask(ctx, taskID); err == nil {
		workspaceID, delegatedBy = t.WorkspaceID, t.CreatedByWorkspaceID
	}
	listeners.TaskChanged(workspaceID, taskID, delegatedBy)
}

// taskEventPayload loads the task an SSE event is about, with its messages.
//
// Tool calls are left out: they arrive one at a time as toolCall.updated, and
// a client keeps the relations a payload does not carry (mergeTaskUpdate).
// Reloading every call on each event grew as N² over a long run (#921).
//
// A relation that fails to load is left as it is instead of failing the
// publish: an event that reports a status change late-but-complete is worth
// more than no event at all.
func taskEventPayload(ctx context.Context, repo TaskReader, taskID int64) (model.Task, error) {
	t, err := repo.SystemGetTask(ctx, taskID)
	if err != nil {
		return model.Task{}, err
	}
	if messages, err := repo.ListMessages(ctx, t.ID); err == nil {
		t.Messages = messages
	}
	return t, nil
}
