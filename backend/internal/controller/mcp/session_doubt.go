// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A command names no task, so allow-all answers it only if every task it may be
// for allows it. Which those are follows from the tasks as stored and the clock:
// nothing remembered of who was on what decides it.

// leftoverFor is how long an agent may still run a command for a task it left.
const leftoverFor = 10 * time.Minute

// tasksInHandFunc lists what a command asked for at asked by the agent known by
// agentIDs may be for: this workspace's open and not started tasks, and the
// account's changed since.
type tasksInHandFunc func(ctx context.Context, agentIDs []int64, since, asked time.Time) ([]entity.TaskInHand, error)

// SetTasksInHand gives the server that read. Without it allow-all answers only a
// request that names its task.
func (ps *WorkspaceServer) SetTasksInHand(read tasksInHandFunc) { ps.tasksInHand = read }

// eachAllows reports whether every task that a session's command, asked for at
// asked and shown on t, may be for allows it. Leave none out: another's setting
// would approve its commands. What cannot be read allows nothing.
func (ps *WorkspaceServer) eachAllows(ctx context.Context, sessID string, t entity.Task, asked time.Time) bool {
	agent := ps.sessionClient(sessID)
	if agent == nil || ps.tasksInHand == nil || !ps.runsAgent(agent, t.ChosenAgentID) || !isOpen(t) && t.Status != "notstarted" {
		return false
	}
	since := asked.Add(-leftoverFor)
	// Before the list: a task set ongoing since is in that already.
	on, _ := ps.mappedTask(sessID)
	given := ps.givenTask(sessID)
	tasks, err := ps.tasksInHand(ctx, ps.agentIDs(agent), since, asked)
	if err != nil {
		return false
	}
	listed := func(id int64) bool {
		return slices.ContainsFunc(tasks, func(o entity.TaskInHand) bool { return o.ID == id })
	}
	// One of its own that is gone may have been off.
	if on != 0 && !listed(on) {
		if _, err := ps.taskRow(ctx, on); err != nil {
			return false
		}
	}
	if given.id != 0 && !given.at.Before(since) && !listed(given.id) {
		return false
	}
	// The human's own is an agent's only once one took it up.
	its := func(o entity.TaskInHand) bool {
		return o.WorkspaceID == ps.workspaceID && ps.runsAgent(agent, o.ChosenAgentID) && (o.Assignee != "human" || o.ChosenAgentID != 0 || o.TakenUp)
	}
	working, givenWaits := false, false
	for _, o := range tasks {
		working = working || its(o) && o.Status == "ongoing" && !o.StartedSince
		givenWaits = givenWaits || its(o) && o.Status == "notstarted" && o.ID == given.id
	}
	mayBeFor := func(o entity.TaskInHand) bool {
		late := !o.UpdatedAt.Before(since)
		if o.ID == t.ID || late && (o.TakenUp || o.ID == on || o.ID == given.id) {
			return true // whatever became of it: closed, handed on, moved
		}
		if !its(o) {
			return false
		}
		switch o.Status {
		case "ongoing":
			return true
		case "blocked":
			return late || !working
		case "completed", "rejected", "paused":
			return late
		case "notstarted":
			if o.Assignee == "human" {
				return false
			}
			if o.ID == given.id {
				return !working || !given.at.Before(since)
			}
			// Any, while it is not known which one the agent was given by then.
			return !working && !givenWaits || given.at.After(asked)
		}
		return false
	}
	return !slices.ContainsFunc(tasks, func(o entity.TaskInHand) bool {
		return mayBeFor(o) && (!o.AllowAllCommands || o.Assignee == "human" ||
			o.ID != t.ID && o.GivenBackAt != nil && asked.Before(*o.GivenBackAt)) // t's own is waitedForHuman's
	})
}

// agentIDs are what tasks, and their history, may name an agent by.
func (ps *WorkspaceServer) agentIDs(agent *agentlink.ClientInfo) []int64 {
	if ps.agentSessions == nil {
		return nil
	}
	ids := []int64{ps.agentSessions.AgentID(agent.Name), ps.agentSessions.AgentID(agent.Agent)}
	return slices.DeleteFunc(ids, func(id int64) bool { return id == 0 }) // 0 names nobody
}

// askedAt is when a call shown on t was first asked for, before a restart too.
func (c *permissionCall) askedAt(t entity.Task) time.Time {
	at := c.filedAt
	for _, m := range t.Messages {
		if card := cardOf(m); m.CreatedAt.Before(at) && card.Type == messageTypePermission && card.RequestID == c.p.RequestID &&
			(card.Status == "pending" || card.Expired) && card.asksFor(c.p) {
			at = m.CreatedAt
		}
	}
	return at
}

// givenTask is the not started task a session was given last: pushed to it, or
// read as its next. left says that it took up, or replied in, another since.
type givenTask struct {
	id   int64
	at   time.Time
	left bool
}

func (ps *WorkspaceServer) noteGiven(sessID string, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionGiven == nil {
		ps.sessionGiven = map[string]givenTask{}
	}
	ps.sessionGiven[sessID] = givenTask{id: taskID, at: time.Now()}
}

func (ps *WorkspaceServer) givenTask(sessID string) givenTask {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return ps.sessionGiven[sessID]
}

// leaveGivenLocked notes that a session went on to another task than it was
// given. The caller holds sessionTasksMu.
func (ps *WorkspaceServer) leaveGivenLocked(sessID string, to int64) {
	if given, ok := ps.sessionGiven[sessID]; ok && given.id != to {
		given.left = true
		ps.sessionGiven[sessID] = given
	}
}

// givenInstead is where a request is shown whose session is on taskID, 0 for
// none: on the not started task it was given when that one is parked as blocked,
// where nobody looks. One not found was moved away: what is asked for it is
// refused, never put on another. One asked there already stays on its card.
func (ps *WorkspaceServer) givenInstead(ctx context.Context, sessID string, p agentlink.PermissionRequest, taskID int64) int64 {
	given := ps.givenTask(sessID)
	if given.id == 0 || given.left || given.id == taskID {
		return taskID
	}
	if taskID != 0 {
		if on, err := ps.getTask(ctx, taskID); err != nil || on.Status != "blocked" || openCard(on, p) != 0 {
			return taskID
		}
	}
	t, err := ps.taskRow(ctx, given.id)
	if err != nil || t.Status != "notstarted" || t.Assignee == "human" || t.ChosenAgentID != 0 && !ps.names(sessID, t) {
		return taskID
	}
	return given.id
}
