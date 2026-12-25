// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The task an MCP session is on. Claude Code's permission requests name no
// task, so this decides which one they belong to. Two things move it: the
// agent works on a task (sets it ongoing, or replies in one it has open), and,
// only while the one it is on is not open, a task of its own that passes
// through its hands (offerSessionTask). A session on none falls back to
// fallbackTask, a guess: a task the agent itself names always beats it.

func sessionIDOf(req *mcp.CallToolRequest) string {
	if req == nil || req.GetSession() == nil {
		return ""
	}
	return req.GetSession().ID()
}

func (ps *WorkspaceServer) mappedTask(sessID string) (int64, bool) {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	id, ok := ps.sessionTasks[sessID]
	return id, ok
}

// taskTakeUp is an agent setting a task ongoing: the agent the task named then,
// so that naming another later is what hands it on, and which take up it was.
type taskTakeUp struct {
	agentID int64
	n       uint64
}

// takeUp puts a session on a task its agent set ongoing.
func (ps *WorkspaceServer) takeUp(sessID string, t entity.Task) {
	if sessID == "" {
		return // every sessionless caller would read it back as its own
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	ps.sessionTasks[sessID] = t.ID
	if ps.sessionTakeUps == nil {
		ps.sessionTakeUps = map[string]taskTakeUp{}
	}
	ps.takeUps++
	ps.sessionTakeUps[sessID] = taskTakeUp{agentID: t.ChosenAgentID, n: ps.takeUps}
}

// sessionPlace is the task a session was on when read, 0 for none.
type sessionPlace struct {
	taskID int64
	taskTakeUp
}

func (ps *WorkspaceServer) placeOf(sessID string) sessionPlace {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return sessionPlace{ps.sessionTasks[sessID], ps.sessionTakeUps[sessID]}
}

// moveSession moves a session that is still where it was read to be, so a slow
// call never undoes a task taken up meanwhile, not even the same one again.
func (ps *WorkspaceServer) moveSession(sessID string, from sessionPlace, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if (sessionPlace{ps.sessionTasks[sessID], ps.sessionTakeUps[sessID]}) == from {
		ps.sessionTasks[sessID] = taskID
		delete(ps.sessionTakeUps, sessID)
	}
}

// followReply puts a session on the task it replied in when that is one its
// agent has open. A note on any other is not work on it, nor is one on a task of
// the human's, even one it took up: only setting that ongoing again is.
func (ps *WorkspaceServer) followReply(ctx context.Context, sessID string, taskID int64) {
	from := ps.placeOf(sessID)
	if sessID == "" || from.taskID == taskID {
		return
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return
	}
	if isOpen(t) && t.Assignee != "human" && (t.ChosenAgentID == 0 || ps.names(sessID, t)) {
		ps.moveSession(sessID, from, taskID)
		return
	}
	ps.offerSessionTask(ctx, sessID, t, false)
}

// offerSessionTask gives a session whose own task is not open one that passed
// through its agent's hands: closed, handed to it, or noted on. With none, the
// next request would reach nobody.
//
// Not while the agent has a task ongoing that names it, unless another live
// session of its is on that, or t is one it closed that names it as well. Never
// another attached agent's, and the human's only while it is ongoing or once
// the agent took it up, and with no ongoing one of the agent's own.
func (ps *WorkspaceServer) offerSessionTask(ctx context.Context, sessID string, t entity.Task, closed bool) {
	from, keeps := ps.keepsTask(ctx, sessID)
	if keeps || from.taskID == t.ID {
		return
	}
	on, err := ps.fallbackTask(ctx, sessID)
	if err != nil && !errors.Is(err, entity.ErrNotFound) {
		return
	}
	ongoing := on.Status == "ongoing" && on.ID != t.ID
	if ongoing && ps.names(sessID, on) && !ps.onAnotherSession(sessID, on.ID) && !(closed && ps.names(sessID, t)) {
		if from.taskID != 0 {
			ps.moveSession(sessID, from, on.ID) // off the closed one
		}
		return
	}
	if !ps.notAnothers(sessID, t) {
		return
	}
	if t.Assignee == "human" && (t.Status != "ongoing" && !ps.names(sessID, t) ||
		ongoing && on.Assignee == "agent" && ps.mayRun(ps.sessionClient(sessID), on)) {
		return
	}
	ps.moveSession(sessID, from, t.ID)
}

// keepsTask reports whether a session stays on the task it is on, from: that is
// open and was not handed to another agent here since, or could not be read.
func (ps *WorkspaceServer) keepsTask(ctx context.Context, sessID string) (from sessionPlace, keeps bool) {
	from = ps.placeOf(sessID)
	if sessID == "" || from.taskID == 0 {
		return from, sessID == ""
	}
	on, err := ps.getTask(ctx, from.taskID)
	if err != nil {
		return from, !errors.Is(err, entity.ErrNotFound)
	}
	return from, isOpen(on) && (from.n != 0 && from.agentID == on.ChosenAgentID || ps.notAnothers(sessID, on))
}

// fallbackTask is the open task that a session on none most likely works on,
// ErrNotFound for none: the first by fallbackRank, then one no other live
// session is on, then the one it fell back to before, or an edit to another
// would send the next request there.
//
// It is a guess, so a task the agent names itself always beats it.
func (ps *WorkspaceServer) fallbackTask(ctx context.Context, sessID string) (entity.Task, error) {
	var open []entity.Task
	for _, assignee := range []string{"agent", "human"} {
		tasks, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}, Assignee: assignee})
		if err != nil {
			return entity.Task{}, err
		}
		open = append(open, tasks...)
	}
	agent := ps.sessionClient(sessID)
	ps.sessionTasksMu.RLock()
	before := ps.sessionGuesses[sessID].taskID
	ps.sessionTasksMu.RUnlock()
	best, bestKey := entity.Task{}, []int(nil)
	for _, t := range open {
		rank, ok := ps.fallbackRank(agent, t)
		if !ok {
			continue
		}
		key := []int{rank, 0, 1}
		if ps.onAnotherSession(sessID, t.ID) {
			key[1] = 1
		}
		if t.ID == before {
			key[2] = 0
		}
		if bestKey == nil || slices.Compare(key, bestKey) < 0 {
			best, bestKey = t, key
		}
	}
	if bestKey == nil {
		return entity.Task{}, entity.ErrNotFound
	}
	return best, nil
}

// fallbackRank orders the open tasks an agent may be on, likeliest first, and
// is false for one it is not on. Ongoing beats blocked, which says little of
// what runs now. A task of the human's counts only once an agent took it up,
// which names that agent.
func (ps *WorkspaceServer) fallbackRank(agent *agentlink.ClientInfo, t entity.Task) (int, bool) {
	humans := t.Assignee == "human"
	rank := 0
	switch {
	case humans && t.ChosenAgentID == 0:
		return 0, false
	case agent == nil && humans:
		rank = 3
	case agent == nil:
		rank = 0
	case t.ChosenAgentID != 0 && ps.mayRun(agent, t) && !humans:
		rank = 0
	case t.ChosenAgentID == 0:
		rank = 1
	case ps.mayRun(agent, t):
		rank = 2
	case !humans && !ps.agentAttached(t.ChosenAgentID):
		rank = 3
	default:
		return 0, false
	}
	if t.Status == "blocked" {
		rank += 4
	}
	return rank, true
}

// sessionGuess is the ongoing task a request on no task fell back to. It is
// sure unless the task names an agent and the session's is not known.
type sessionGuess struct {
	taskID int64
	sure   bool
}

func (ps *WorkspaceServer) rememberGuess(sessID string, t entity.Task) {
	if sessID == "" || t.Status != "ongoing" {
		return
	}
	guess := sessionGuess{taskID: t.ID, sure: t.ChosenAgentID == 0 || ps.sessionClient(sessID) != nil}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionGuesses == nil {
		ps.sessionGuesses = map[string]sessionGuess{}
	}
	ps.sessionGuesses[sessID] = guess
}

// isOpen reports whether a task is being worked on.
func isOpen(t entity.Task) bool { return t.Status == "ongoing" || t.Status == "blocked" }

// names reports whether a task names the session's agent, as one it set ongoing
// does.
func (ps *WorkspaceServer) names(sessID string, t entity.Task) bool {
	agent := ps.sessionClient(sessID)
	return agent != nil && t.ChosenAgentID != 0 && ps.mayRun(agent, t)
}

// sessionsOn lists the sessions on a task, counting for one on none the task it
// last fell back to.
func (ps *WorkspaceServer) sessionsOn(taskID int64) []string {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	var on []string
	for sessID, id := range ps.sessionTasks {
		if id == taskID {
			on = append(on, sessID)
		}
	}
	for sessID, guess := range ps.sessionGuesses {
		if _, mapped := ps.sessionTasks[sessID]; !mapped && guess.sure && guess.taskID == taskID {
			on = append(on, sessID)
		}
	}
	return on
}

// onAnotherSession reports whether a live session other than sessID is on a task.
func (ps *WorkspaceServer) onAnotherSession(sessID string, taskID int64) bool {
	return slices.ContainsFunc(ps.sessionsOn(taskID), func(id string) bool { return id != sessID && ps.isStreaming(id) })
}

// notAnothers reports whether a task names no other agent attached here.
func (ps *WorkspaceServer) notAnothers(sessID string, t entity.Task) bool {
	return ps.mayRun(ps.sessionClient(sessID), t) || !ps.agentAttached(t.ChosenAgentID)
}

// mayRun reports whether a task names agent or none; any task does for an
// agent that is not known.
func (ps *WorkspaceServer) mayRun(agent *agentlink.ClientInfo, t entity.Task) bool {
	return agent == nil || ps.runsAgent(agent, t.ChosenAgentID)
}

// sessionClient is the agent behind a session: what it reported, else its
// client's own name while it holds a stream, as Agents lists it. nil when that
// is not known: a client that only POSTs, or that an attached native agent
// opened for its tools, may go by another name than its tasks do.
func (ps *WorkspaceServer) sessionClient(sessID string) *agentlink.ClientInfo {
	if reported := ps.reportedAgent(sessID); reported != nil || !ps.isStreaming(sessID) || ps.mcpServer == nil {
		return reported
	}
	for sess := range ps.mcpServer.Sessions() {
		if sess.ID() == sessID {
			if info := clientInfoFrom(sess.InitializeParams()); !isCLI(info) {
				return info
			}
		}
	}
	return nil
}
