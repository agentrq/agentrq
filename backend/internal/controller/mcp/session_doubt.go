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

// A command names no task, and which one its session is on is not always sure: a
// person wrote in another, its own is blocked, the server has just started. Then
// allow-all answers only if every task the command may be for allows it: with
// one that does not, or that cannot be read, the person is asked.

// eachAllows reports whether every task a session's command may be for, shown on
// t, would allow it.
func (ps *WorkspaceServer) eachAllows(ctx context.Context, sessID, requestID string, t entity.Task) bool {
	if ps.sessionClient(sessID) == nil {
		return false
	}
	tasks, held := ps.mayBeOn(ctx, sessID, t)
	if !held && !ps.itsOwn(sessID, t) {
		return false
	}
	return !slices.ContainsFunc(tasks, func(o entity.Task) bool { return !ps.wouldAllow(ctx, sessID, requestID, t, o) })
}

// itsOwn reports whether t is surely for this session, which took none up here:
// it names its agent, or was given to it, and no other session may have it.
func (ps *WorkspaceServer) itsOwn(sessID string, t entity.Task) bool {
	agentID := t.ChosenAgentID
	if agentID == 0 && ps.agentSessions != nil {
		agentID = ps.agentSessions.AgentID(launchName(ps.sessionClient(sessID)))
	}
	return (ps.names(sessID, t) || ps.givenTask(sessID) == t.ID) && !ps.attachedElsewhere(sessID, agentID) && !ps.takenByAnotherSince(sessID, t)
}

// wouldAllow reports whether o, which a command shown on t may be for, would by
// itself allow it. What only t's own answer depends on is its caller's to check.
func (ps *WorkspaceServer) wouldAllow(ctx context.Context, sessID, requestID string, t, o entity.Task) bool {
	if !o.AllowAllCommands || o.Assignee == "human" || !isOpen(o) && o.Status != "notstarted" || !ps.mayBeIts(sessID, o) {
		return false
	}
	if o.ID == t.ID {
		return true
	}
	if closing, _ := ps.takenBy(ctx, o.ID); closing != 0 {
		return false
	}
	if o.GivenBackAt == nil {
		return true
	}
	// Its card may be on either.
	if waitedForHuman(entity.Task{GivenBackAt: o.GivenBackAt, Messages: t.Messages}, requestID) {
		return false
	}
	whole, err := ps.getTask(ctx, o.ID)
	return err == nil && !waitedForHuman(whole, requestID)
}

// mayBeOn lists every task a session's command may be for: t, which it is shown
// on, first, and an empty one for what cannot be read. held says that the session
// has one it took up. While its agent is not known, any agent's count.
//
// Shown on the ongoing one it took up, that is this one and what a helper or a
// person's message set ongoing since; else, as it may turn to any, every one that
// is ongoing, blocked or not started, and what ended since: of its own alone
// while it has an ongoing one.
func (ps *WorkspaceServer) mayBeOn(ctx context.Context, sessID string, t entity.Task) (tasks []entity.Task, held bool) {
	tasks = []entity.Task{t}
	add := func(more []entity.Task, read bool) {
		if !read {
			more = []entity.Task{{}}
		}
		for _, o := range more {
			if !slices.ContainsFunc(tasks, func(in entity.Task) bool { return in.ID == o.ID }) {
				tasks = append(tasks, o)
			}
		}
	}
	k, on, err := ps.lastHeld(ctx, sessID, t)
	held = k.id != 0
	switch {
	case err != nil:
		add(nil, false)
		return tasks, false
	case held && on.ID == t.ID && on.Status == "ongoing":
		add(ps.helperTookLater(ctx, sessID, k))
		return tasks, true
	case held:
		add([]entity.Task{on}, true)
	case t.Status == "ongoing" && t.ChosenAgentID != 0 && ps.mayBeIts(sessID, t) && time.Since(ps.startedAt) >= reconnectGrace:
		add(ps.otherOngoing(ctx, sessID, t)) // as surelyStillOn
		return tasks, false
	}
	// The human's own counts only once an agent had it.
	agents := func(o entity.Task) bool {
		return o.Assignee != "human" || o.ChosenAgentID != 0 || o.Status == "ongoing" && ps.takenUp(o.ID)
	}
	add(ps.maybeOn(ctx, sessID, agents, "ongoing", "blocked", "notstarted"))
	since := ps.startedAt.Add(-reconnectGrace)
	if held {
		since = k.at
	}
	add(ps.endedSince(ctx, sessID, since, held && on.Status == "ongoing"))
	return tasks, held
}

// endedSince lists what a session may still run a command for although it was
// closed, or handed on, since; with own, only of those it took up here. read is
// false when one is gone or cannot be read.
func (ps *WorkspaceServer) endedSince(ctx context.Context, sessID string, since time.Time, own bool) (ended []entity.Task, read bool) {
	var closed []entity.Task
	if !own {
		var err error
		// The latest first, so a full list is whole when its last is from before.
		closed, err = ps.listTasks(ctx, ListTasksFilter{Status: []string{"completed", "rejected"}, Limit: maybeOnLimit})
		if err != nil || len(closed) >= maybeOnLimit && !closed[len(closed)-1].UpdatedAt.Before(since) {
			return nil, false
		}
	}
	for _, lost := range ps.lostBySession(sessID) {
		if lost.at.Before(since) {
			continue
		}
		o, err := ps.taskRow(ctx, lost.id)
		if err != nil {
			return nil, false
		}
		ended = append(ended, o)
	}
	for _, k := range ps.takenBySession(sessID) {
		o, err := ps.taskRow(ctx, k.id)
		if err != nil {
			return nil, false
		}
		if !k.stillHas(o) && !o.UpdatedAt.Before(since) {
			ended = append(ended, o)
		}
	}
	for _, o := range closed {
		if !o.UpdatedAt.Before(since) && ps.mayBeIts(sessID, o) && (o.Assignee != "human" || o.ChosenAgentID != 0) {
			ended = append(ended, o)
		}
	}
	return ended, true
}

// laterAllow reports whether each task a session took up after k, and has no
// more, allowed all while it had it: it may still run a command for one of them.
// One a person took from it, or that cannot be read, did not.
func (ps *WorkspaceServer) laterAllow(ctx context.Context, sessID string, k takenTask) bool {
	var ids []int64
	for _, later := range ps.takenBySession(sessID) {
		if later.n > k.n {
			ids = append(ids, later.id)
		}
	}
	for _, lost := range ps.lostBySession(sessID) {
		if lost.at.After(k.at) {
			ids = append(ids, lost.id)
		}
	}
	return !slices.ContainsFunc(ids, func(id int64) bool {
		o, err := ps.taskRow(ctx, id)
		closing, _ := ps.takenBy(ctx, id)
		return err != nil || closing != 0 || !o.AllowAllCommands || o.Assignee == "human" || !ps.mayBeIts(sessID, o)
	})
}

// lostTask is a task another session took up from the one that had it, 0 for
// those no longer remembered.
type lostTask struct {
	id int64
	at time.Time
}

// lostKept is how many of them are remembered of a session.
const lostKept = 50

// loseLocked notes one. The caller holds sessionTasksMu.
func (ps *WorkspaceServer) loseLocked(sessID string, t lostTask) {
	if ps.sessionLost == nil {
		ps.sessionLost = map[string][]lostTask{}
	}
	lost := append(ps.sessionLost[sessID], t)
	if len(lost) > lostKept {
		lost = lost[1:]
		lost[0].id = 0
	}
	ps.sessionLost[sessID] = lost
}

func (ps *WorkspaceServer) lostBySession(sessID string) []lostTask {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return slices.Clone(ps.sessionLost[sessID])
}

// takenUp reports whether any session, a helper or a person's message took a
// task up, or may have.
func (ps *WorkspaceServer) takenUp(taskID int64) bool {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	if ps.takenForgot > 0 {
		return true
	}
	for _, tasks := range ps.sessionTaken {
		if slices.ContainsFunc(tasks, func(k takenTask) bool { return k.id == taskID }) {
			return true
		}
	}
	return false
}

// noteGiven notes the not started task a session was given: pushed to it, or
// read as its next.
func (ps *WorkspaceServer) noteGiven(sessID string, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionGiven == nil {
		ps.sessionGiven = map[string]int64{}
	}
	ps.sessionGiven[sessID] = taskID
}

func (ps *WorkspaceServer) givenTask(sessID string) int64 {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return ps.sessionGiven[sessID]
}

// forgetGiven notes that a session replied in another task than it was given.
func (ps *WorkspaceServer) forgetGiven(sessID string, repliedIn int64) {
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionGiven[sessID] != repliedIn {
		delete(ps.sessionGiven, sessID)
	}
}

// givenInstead is where a request is shown whose session is on taskID, 0 for
// none: on the not started task it was given when that one is parked as blocked,
// where nobody looks. One not found was moved away: what is asked for it is
// refused, never put on another. One asked there already stays on its card.
func (ps *WorkspaceServer) givenInstead(ctx context.Context, sessID string, p agentlink.PermissionRequest, taskID int64) int64 {
	id := ps.givenTask(sessID)
	if id == 0 || id == taskID {
		return taskID
	}
	if taskID != 0 {
		if on, err := ps.getTask(ctx, taskID); err != nil || on.Status != "blocked" || openCard(on, p) != 0 {
			return taskID
		}
	}
	t, err := ps.taskRow(ctx, id)
	if err != nil || t.Status != "notstarted" || t.Assignee == "human" || t.ChosenAgentID != 0 && !ps.names(sessID, t) {
		return taskID
	}
	return id
}
