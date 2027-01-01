// Copyright 2027 Contextual, Inc. https://agentrq.com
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
// for allows it. Which those are follows from the tasks as stored and the clock,
// and from handNotes for what no row tells.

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
// would approve its commands. What cannot be read allows nothing. wasOn are the
// tasks that sessions it was asked on before were on.
func (ps *WorkspaceServer) eachAllows(ctx context.Context, sessID string, t entity.Task, asked time.Time, wasOn ...int64) bool {
	agent := ps.sessionClient(sessID)
	if agent == nil || ps.tasksInHand == nil || !ps.runsAgent(agent, t.ChosenAgentID) || !isOpen(t) && t.Status != "notstarted" {
		return false
	}
	since := asked.Add(-leftoverFor)
	// Before the list: a task set ongoing since is in that already.
	on, _ := ps.mappedTask(sessID)
	wasOn = append(wasOn, on)
	tasks, err := ps.tasksInHand(ctx, ps.agentIDs(agent), since, asked)
	if err != nil {
		return false
	}
	// After it: one that is gone from the list was noted before it went.
	hands := ps.hands()
	if !hands.goneAt.Before(since) {
		return false
	}
	given, known := map[int64]time.Time{}, map[int64]bool{} // known: to this session, by then
	for _, g := range hands.given {
		if g.sessID == sessID && !g.first.After(asked) {
			known[g.id] = true
		}
		if ps.runsAgent(agent, g.agentID) && g.at.After(given[g.id]) {
			given[g.id] = g.at
		}
	}
	reads := map[int64]bool{} // by this agent in that time; true: then its own to run
	for _, r := range hands.reads {
		if ps.runsAgent(agent, r.agentID) && !r.at.Before(since) && !r.at.After(asked) {
			reads[r.id] = reads[r.id] || !r.humans && ps.runsAgent(agent, r.named)
		}
	}
	// The human's own is an agent's only once one took it up.
	its := func(o entity.TaskInHand) bool {
		return o.WorkspaceID == ps.workspaceID && ps.runsAgent(agent, o.ChosenAgentID) && (o.Assignee != "human" || o.ChosenAgentID != 0 || o.TakenUp)
	}
	working, givenWaits := false, false
	for _, o := range tasks {
		working = working || its(o) && o.Status == "ongoing" && !o.StartedSince
		givenWaits = givenWaits || its(o) && o.Status == "notstarted" && known[o.ID]
	}
	mayBeFor := func(o entity.TaskInHand) bool {
		late, givenAt := !o.UpdatedAt.Before(since), given[o.ID]
		wasIts, read := reads[o.ID]
		read = read || since.Before(hands.readsFrom) // or it may have been
		if o.ID == t.ID || late && (o.TakenUp || slices.Contains(wasOn, o.ID) || !givenAt.IsZero() || wasIts) {
			return true // whatever became of it: closed, handed on, moved
		}
		if !its(o) {
			return false
		}
		switch o.Status {
		case "ongoing":
			return true
		case "blocked":
			return late || read || !working
		case "completed", "rejected", "paused":
			return late
		case "notstarted":
			if o.Assignee == "human" {
				return false
			}
			if read || since.Before(hands.from) { // it may have been given before
				return true
			}
			if !givenAt.IsZero() {
				return !working || !givenAt.Before(since)
			}
			return !working && !givenWaits // any, while it is not known which one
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

// givenTask is a not started task that a session was given, pushed to it or read
// as its next, first and last, and the agent it named then, else the session's,
// 0 for one not known. left says that the session took up, or replied in, another
// since.
type givenTask struct {
	id, agentID int64
	sessID      string
	first, at   time.Time
	left        bool
}

// taskRead is a read of a not started or blocked task by its id: by which agent,
// 0 for one not known, and whose the task was then. It may be only a look, so it
// gives the task a say and never takes another's, nor tells where a request
// belongs.
type taskRead struct {
	id, agentID, named int64
	humans             bool
	at                 time.Time
}

// handNotes is what no task's row tells: the not started tasks given, by session,
// the last one last, and those read by id; since when none of either is
// forgotten; and when a task that does not allow all was last deleted or moved
// away.
type handNotes struct {
	given                   []givenTask
	reads                   []taskRead
	from, readsFrom, goneAt time.Time
}

// givenKept is how many given tasks are remembered, and how many reads.
const givenKept = 500

// noteHands is the one write of handNotes, and hands the one read.
func (ps *WorkspaceServer) noteHands(write func(*handNotes)) {
	ps.handsMu.Lock()
	defer ps.handsMu.Unlock()
	write(&ps.handNotes)
	if n := len(ps.handNotes.given) - givenKept; n > 0 {
		ps.handNotes.from = ps.handNotes.given[n-1].at
		ps.handNotes.given = slices.Delete(ps.handNotes.given, 0, n)
	}
	if n := len(ps.handNotes.reads) - givenKept; n > 0 {
		ps.handNotes.readsFrom = ps.handNotes.reads[n-1].at
		ps.handNotes.reads = slices.Delete(ps.handNotes.reads, 0, n)
	}
}

func (ps *WorkspaceServer) hands() handNotes {
	ps.handsMu.Lock()
	defer ps.handsMu.Unlock()
	notes := ps.handNotes
	notes.given, notes.reads = slices.Clone(notes.given), slices.Clone(notes.reads)
	return notes
}

func (ps *WorkspaceServer) noteGiven(sessID string, t entity.Task) {
	given := givenTask{id: t.ID, agentID: t.ChosenAgentID, sessID: sessID, at: time.Now()}
	if name := launchName(ps.sessionClient(sessID)); given.agentID == 0 && name != "" && ps.agentSessions != nil {
		given.agentID = ps.agentSessions.AgentID(name)
	}
	given.first = given.at
	ps.noteHands(func(n *handNotes) {
		n.given = slices.DeleteFunc(n.given, func(g givenTask) bool {
			again := g.id == t.ID && g.sessID == sessID
			if again {
				given.first = g.first
			}
			return again
		})
		n.given = append(n.given, given)
	})
}

func (ps *WorkspaceServer) noteRead(reader *agentlink.ClientInfo, t entity.Task) {
	read := taskRead{id: t.ID, named: t.ChosenAgentID, humans: t.Assignee == "human", at: time.Now()}
	if name := launchName(reader); name != "" && ps.agentSessions != nil {
		read.agentID = ps.agentSessions.AgentID(name)
	}
	ps.noteHands(func(n *handNotes) { n.reads = append(n.reads, read) })
}

// leaveGiven notes that a session went on to another task than those it was
// given.
func (ps *WorkspaceServer) leaveGiven(sessID string, to int64) {
	ps.noteHands(func(n *handNotes) {
		for i, g := range n.given {
			n.given[i].left = g.left || g.sessID == sessID && g.id != to
		}
	})
}

// TaskGoing notes a task about to be deleted or moved away, whose row then no
// longer says that a command may be for it. One closed ended when it was closed.
func (ps *WorkspaceServer) TaskGoing(t entity.Task) {
	humans := t.Assignee == "human"
	if t.AllowAllCommands && !humans || humans && t.ChosenAgentID == 0 && t.Status == "notstarted" || t.Status == "cron" {
		return
	}
	at := time.Now()
	if isClosed(t) {
		at = t.UpdatedAt
	}
	ps.noteHands(func(n *handNotes) {
		if at.After(n.goneAt) {
			n.goneAt = at
		}
	})
}

// givenInstead is where a request is shown whose session is on taskID, 0 for
// none: on the not started task it was given when that one is parked as blocked,
// where nobody looks. One not found was moved away: what is asked for it is
// refused, never put on another. One asked there already stays on its card.
func (ps *WorkspaceServer) givenInstead(ctx context.Context, sessID string, p agentlink.PermissionRequest, taskID int64) int64 {
	var given givenTask
	for _, g := range ps.hands().given {
		if g.sessID == sessID {
			given = g
		}
	}
	if sessID == "" || given.id == 0 || given.left || given.id == taskID {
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
