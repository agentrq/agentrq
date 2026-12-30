// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
)

// The task an MCP session is on. Claude Code's permission requests name no
// task, so this decides which one they belong to. Two things move it: the
// agent works on a task (sets it ongoing, or replies in one it has open), and,
// only while the one it is on is not open, a task of its own that passes
// through its hands (offerSessionTask). A session on none falls back to
// fallbackTask, a guess: a task the agent itself names always beats it.
//
// Being on a task decides where a request is shown. Whether that task's
// allow-all may answer it is allowsAll's to say, which asks for more.

// takenTask is a task a session set ongoing itself, the agent it named then (0:
// none), which take up it was, and whether it was for some agent here rather than
// its own: by a helper, such as agentrq-ws, or by a person's message.
type takenTask struct {
	id, agentID int64
	n           uint64
	helper      bool
	at          time.Time
}

// SetTaskRow gives the server a read of a task without its thread, which every
// permission request would load otherwise.
func (ps *WorkspaceServer) SetTaskRow(read GetTaskFunc) { ps.getTaskRow = read }

func (ps *WorkspaceServer) taskRow(ctx context.Context, id int64) (entity.Task, error) {
	if ps.getTaskRow != nil {
		return ps.getTaskRow(ctx, id)
	}
	return ps.getTask(ctx, id)
}

// stillHas reports whether the session that took a task up has it still: open,
// and not handed on.
func (k takenTask) stillHas(t entity.Task) bool {
	return isOpen(t) && (t.ChosenAgentID == 0 || t.ChosenAgentID == k.agentID)
}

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

// takeUp puts a session on the task it set ongoing. No other session has it any
// more, unless this one is only an agent's helper.
func (ps *WorkspaceServer) takeUp(req *mcp.CallToolRequest, t entity.Task) {
	ps.takeUpFrom(req, t, nil)
}

// takeUpFrom is takeUp, but, given from, only while the session is still there
// and no other session took t up since.
func (ps *WorkspaceServer) takeUpFrom(req *mcp.CallToolRequest, t entity.Task, from *replyStart) {
	sessID := sessionIDOf(req)
	if sessID == "" {
		return // every sessionless caller would read it back as its own
	}
	taken := takenTask{id: t.ID, agentID: t.ChosenAgentID, helper: ps.callerInfo(req) == nil, at: time.Now()}
	if name := launchName(ps.callerInfo(req)); taken.agentID == 0 && name != "" && ps.agentSessions != nil {
		taken.agentID = ps.agentSessions.AgentID(name) // named a moment ago
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if from != nil && (ps.placeLocked(sessID) != from.from || ps.takenSinceLocked(sessID, t.ID, from.takeUps, 0)) {
		return
	}
	ps.sessionTasks[sessID] = t.ID
	delete(ps.sessionGiven, sessID) // it went on to this one
	ps.seenLocked(sessID)
	ps.takeUps++
	taken.n = ps.takeUps
	if ps.sessionTaken == nil {
		ps.sessionTaken = map[string][]takenTask{}
	}
	for id, tasks := range ps.sessionTaken {
		if id == sessID || !taken.helper {
			if id != sessID && slices.ContainsFunc(tasks, func(k takenTask) bool { return k.id == t.ID }) {
				ps.loseLocked(id, lostTask{id: t.ID, at: taken.at})
			}
			ps.sessionTaken[id] = slices.DeleteFunc(tasks, func(k takenTask) bool { return k.id == t.ID })
		}
	}
	ps.sessionTaken[sessID] = append(ps.sessionTaken[sessID], taken)
	ps.forgetOldestLocked()
}

// takenKept is how many take ups are remembered, of all sessions together.
const takenKept = 500

// forgetOldestLocked keeps the take ups at takenKept, but for the task a live
// session is on, or a long run would start asking. A session's list loses its
// oldest first, so what is left of it answers as before; what is lost is in
// takenForgot and helperForgot. The caller holds sessionTasksMu.
func (ps *WorkspaceServer) forgetOldestLocked() {
	for {
		count, oldest, first := 0, "", takenTask{n: ps.takeUps + 1}
		for sessID, tasks := range ps.sessionTaken {
			if len(tasks) == 0 { // its task was taken up by another
				delete(ps.sessionTaken, sessID)
				continue
			}
			count += len(tasks)
			// A list is in the order it was taken up.
			if tasks[0].n < first.n && (ps.sessionTasks[sessID] != tasks[0].id || !ps.isStreaming(sessID)) {
				oldest, first = sessID, tasks[0]
			}
		}
		if count <= takenKept || first.id == 0 {
			return
		}
		ps.takenForgot = max(ps.takenForgot, first.n)
		if first.helper {
			ps.helperForgot = max(ps.helperForgot, first.n)
		}
		ps.sessionTaken[oldest] = slices.Delete(ps.sessionTaken[oldest], 0, 1)
	}
}

// replyStart is a not started task as it was before a reply, which starts it,
// and whether the session had nothing else open then. Its id is 0 when the
// reply starts none.
type replyStart struct {
	task entity.Task
	idle bool
	from sessionPlace

	takeUps uint64 // so far, as of from
}

func (ps *WorkspaceServer) beforeReply(ctx context.Context, req *mcp.CallToolRequest, taskID int64) replyStart {
	sessID := sessionIDOf(req)
	if sessID == "" {
		return replyStart{}
	}
	t, err := ps.taskRow(ctx, taskID)
	if err != nil || t.Status != "notstarted" || t.Assignee == "human" {
		return replyStart{}
	}
	ps.sessionTasksMu.RLock()
	start := replyStart{task: t, from: ps.placeLocked(sessID), takeUps: ps.takeUps}
	ps.sessionTasksMu.RUnlock()
	start.idle = ps.idle(ctx, sessID, t)
	return start
}

// startedByReply takes up a task a reply started, only for a session with nothing
// else open, or it may be a note. Never named: a named task waits for its agent.
func (ps *WorkspaceServer) startedByReply(req *mcp.CallToolRequest, start replyStart) {
	if start.idle {
		ps.takeUpFrom(req, start.task, &start)
	}
}

// idle reports whether a session has no task open but t, which is no other
// agent's. Nobody knows of one whose agent is not known.
func (ps *WorkspaceServer) idle(ctx context.Context, sessID string, t entity.Task) bool {
	if ps.sessionClient(sessID) == nil || t.ChosenAgentID != 0 && !ps.names(sessID, t) {
		return false
	}
	_, keeps := ps.keepsTask(ctx, sessID)
	return !keeps && !ps.maybeOnAnother(ctx, sessID, t)
}

// allowsAll: only for a task the request names or the session set ongoing, or when
// each it may be for allows it (eachAllows), else a guess would approve one task's
// commands by another's setting. Never for one the human has taken over: its
// commands are theirs to approve.
func (ps *WorkspaceServer) allowsAll(ctx context.Context, sessID string, p agentlink.PermissionRequest, t entity.Task) bool {
	if !t.AllowAllCommands || t.Assignee == "human" || ps.AccountClosed() {
		return false
	}
	if p.TaskID != "" {
		return monoflake.IDFromBase62(p.TaskID).Int64() == t.ID && !isClosed(t) && ps.notAnothers(sessID, t)
	}
	// Only the last one still held, and ongoing: a blocked one is parked, and the
	// agent may be running another.
	k, _, err := ps.lastHeld(ctx, sessID, t)
	if err != nil || !ps.laterAllow(ctx, sessID, k) {
		return false
	}
	if k.id == 0 && ps.surelyStillOn(ctx, sessID, t) {
		return true
	}
	if k.id == t.ID && t.Status == "ongoing" {
		if later, read := ps.helperTookLater(ctx, sessID, k); read && len(later) == 0 {
			return true
		}
	}
	return ps.eachAllows(ctx, sessID, p.RequestID, t)
}

// lastHeld is the last task a session took up that it has still, and its row;
// none, with id 0, when it has none.
func (ps *WorkspaceServer) lastHeld(ctx context.Context, sessID string, t entity.Task) (takenTask, entity.Task, error) {
	for _, k := range slices.Backward(ps.takenBySession(sessID)) {
		on, err := t, error(nil)
		if k.id != t.ID {
			on, err = ps.taskRow(ctx, k.id)
		}
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return takenTask{}, entity.Task{}, err
		}
		if err == nil && k.stillHas(on) {
			return k, on, nil
		}
	}
	return takenTask{}, entity.Task{}, nil
}

func (ps *WorkspaceServer) takenBySession(sessID string) []takenTask {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return slices.Clone(ps.sessionTaken[sessID])
}

// waitedForHuman reports whether a command's card waited while the human had the
// task: they may have taken it to stop that very command, so a reconnect after
// they gave it back must not approve it. Turning allow-all on does.
func waitedForHuman(t entity.Task, requestID string) bool {
	return t.GivenBackAt != nil && slices.ContainsFunc(t.Messages, func(m entity.Message) bool {
		if !m.CreatedAt.Before(*t.GivenBackAt) {
			return false
		}
		c := cardOf(m)
		return c.Type == messageTypePermission && c.RequestID == requestID && (c.Status == "pending" || c.Expired)
	})
}

// noteMessaged notes an ongoing task a person's message was sent for: its agent
// may turn to it at once, without setting it ongoing again.
func (ps *WorkspaceServer) noteMessaged(t entity.Task) {
	const person = "" // no session has this id
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionTaken == nil {
		ps.sessionTaken = map[string][]takenTask{}
	}
	ps.takeUps++
	ps.sessionTaken[person] = append(slices.DeleteFunc(ps.sessionTaken[person], func(k takenTask) bool { return k.id == t.ID }),
		takenTask{id: t.ID, agentID: t.ChosenAgentID, n: ps.takeUps, helper: true, at: time.Now()})
	ps.forgetOldestLocked()
}

// helperTookLater lists the tasks a helper, or a person's message, set ongoing
// after own was taken up that are still ongoing and may be this session's: its
// agent may be running one of them now. read is false when that cannot be read.
func (ps *WorkspaceServer) helperTookLater(ctx context.Context, sessID string, own takenTask) (tasks []entity.Task, read bool) {
	later := map[int64]bool{}
	ps.sessionTasksMu.RLock()
	for id, tasks := range ps.sessionTaken {
		for _, k := range tasks {
			if id != sessID && k.helper && k.id != own.id && k.n > own.n {
				later[k.id] = true
			}
		}
	}
	forgot := own.n < ps.helperForgot // which task that was is not known
	ps.sessionTasksMu.RUnlock()
	if !forgot && len(later) == 0 {
		return nil, true
	}
	return ps.maybeOn(ctx, sessID, func(t entity.Task) bool { return t.ID != own.id && (forgot || later[t.ID]) }, "ongoing")
}

// streamedSince notes a session whose stream opened.
func (ps *WorkspaceServer) streamedSince(sessID string) {
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	ps.seenLocked(sessID)
}

// seenLocked notes when a session was first seen, by the take ups so far. The
// caller holds sessionTasksMu.
func (ps *WorkspaceServer) seenLocked(sessID string) {
	if ps.sessionSince == nil {
		ps.sessionSince = map[string]uint64{}
	}
	if _, seen := ps.sessionSince[sessID]; !seen {
		ps.sessionSince[sessID] = ps.takeUps
	}
}

// takenByAnotherSince reports whether another session took a task up after this
// one was first seen: then it is not one this session had before a reconnect.
// An agent the task was moved from since does not count.
func (ps *WorkspaceServer) takenByAnotherSince(sessID string, t entity.Task) bool {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	since, seen := ps.sessionSince[sessID]
	return seen && ps.takenSinceLocked(sessID, t.ID, since, t.ChosenAgentID)
}

// takenSinceLocked reports whether another session than sessID took a task up
// after take up since, for the agent agentID or one not known. True when a take
// up that late has been forgotten. The caller holds sessionTasksMu.
func (ps *WorkspaceServer) takenSinceLocked(sessID string, taskID int64, since uint64, agentID int64) bool {
	if since < ps.takenForgot {
		return true
	}
	for id, tasks := range ps.sessionTaken {
		if id != sessID && slices.ContainsFunc(tasks, func(k takenTask) bool {
			return k.id == taskID && k.n > since && !k.helper && (agentID == 0 || k.agentID == 0 || k.agentID == agentID)
		}) {
			return true
		}
	}
	return false
}

// reconnectGrace is how long after a server is made it takes no session's task
// on trust: long enough for every agent to reconnect.
const reconnectGrace = 2 * time.Minute

// surelyStillOn is the one task taken on trust, so a run on allow-all survives a
// reconnect. Loosen none of it: each condition is a way another task's command
// would be approved.
func (ps *WorkspaceServer) surelyStillOn(ctx context.Context, sessID string, t entity.Task) bool {
	return time.Since(ps.startedAt) >= reconnectGrace && t.Status == "ongoing" && ps.names(sessID, t) && !ps.attachedElsewhere(sessID, t.ChosenAgentID) &&
		!ps.takenByAnotherSince(sessID, t) && !ps.maybeOnAnother(ctx, sessID, t)
}

// maybeOnAnother reports whether another ongoing task than t may be the
// session's.
func (ps *WorkspaceServer) maybeOnAnother(ctx context.Context, sessID string, t entity.Task) bool {
	others, read := ps.otherOngoing(ctx, sessID, t)
	return !read || len(others) > 0
}

// otherOngoing lists them. read is false when they cannot be read.
func (ps *WorkspaceServer) otherOngoing(ctx context.Context, sessID string, t entity.Task) (others []entity.Task, read bool) {
	return ps.maybeOn(ctx, sessID, func(o entity.Task) bool {
		return o.ID != t.ID && (o.Assignee != "human" || o.ChosenAgentID != 0)
	}, "ongoing")
}

// maybeOnLimit is how many tasks are read: a list that long may be cut.
const maybeOnLimit = 100

// maybeOn lists the tasks of a status among which that may be this session's
// agent's (mayBeIts). read is false when they cannot be read
// whole.
func (ps *WorkspaceServer) maybeOn(ctx context.Context, sessID string, which func(entity.Task) bool, status ...string) (tasks []entity.Task, read bool) {
	tasks, err := ps.listTasks(ctx, ListTasksFilter{Status: status, Limit: maybeOnLimit})
	if err != nil || len(tasks) >= maybeOnLimit {
		return nil, false
	}
	return slices.DeleteFunc(tasks, func(o entity.Task) bool { return !which(o) || !ps.mayBeIts(sessID, o) }), true
}

// mayBeIts reports whether a task names the session's agent, or none; any does
// while that agent is not known.
func (ps *WorkspaceServer) mayBeIts(sessID string, t entity.Task) bool {
	return ps.mayRun(ps.sessionClient(sessID), t)
}

// attachedElsewhere reports whether another session than sessID runs the agent.
func (ps *WorkspaceServer) attachedElsewhere(sessID string, agentID int64) bool {
	if ps.mcpServer != nil {
		for sess := range ps.mcpServer.Sessions() {
			if sess.ID() != sessID && ps.isStreaming(sess.ID()) && ps.runsAgent(clientInfoFrom(sess.InitializeParams()), agentID) {
				return true
			}
		}
	}
	return slices.ContainsFunc(ps.linkIDs(), func(id string) bool {
		return id != sessID && ps.reportedAgent(id) != nil && ps.runsAgent(ps.reportedAgent(id), agentID)
	})
}

// sessionPlace is the task a session was on when read, 0 for none.
type sessionPlace struct {
	taskID    int64
	takenTask // how it took that up, if it did
}

func (ps *WorkspaceServer) placeOf(sessID string) sessionPlace {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	return ps.placeLocked(sessID)
}

// placeLocked is placeOf for a caller holding sessionTasksMu.
func (ps *WorkspaceServer) placeLocked(sessID string) sessionPlace {
	place := sessionPlace{taskID: ps.sessionTasks[sessID]}
	for _, k := range ps.sessionTaken[sessID] {
		if k.id == place.taskID {
			place.takenTask = k
		}
	}
	return place
}

// moveSession moves a session that is still where it was read to be, so a slow
// call never undoes a task taken up meanwhile, not even the same one again.
func (ps *WorkspaceServer) moveSession(sessID string, from sessionPlace, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.placeLocked(sessID) == from {
		ps.sessionTasks[sessID] = taskID
	}
}

// followReply puts a session on the task it replied in when that is one its
// agent has open. A note on any other is not work on it, nor is one on a task of
// the human's, even one it took up: only setting that ongoing again is.
func (ps *WorkspaceServer) followReply(ctx context.Context, sessID string, taskID int64) {
	from := ps.placeOf(sessID)
	ps.forgetGiven(sessID, taskID)
	if sessID == "" || from.taskID == taskID {
		return
	}
	t, err := ps.taskRow(ctx, taskID)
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
	on, err := ps.taskRow(ctx, from.taskID)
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
	case !ps.agentAttached(t.ChosenAgentID):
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

// isClosed reports whether a task is done with: completed or rejected.
func isClosed(t entity.Task) bool { return t.Status == "completed" || t.Status == "rejected" }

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

// callerNames are the names the agent behind a tool call goes by: what it
// reported or calls itself. A native agent's tools connection, known by the
// token its link presented, goes by its link's names, since it may introduce
// itself by another. agentrq-ws names nobody and acts for the agent attached.
// nil when that is not one agent.
func (ps *WorkspaceServer) callerNames(req *mcp.CallToolRequest) []string {
	info, linked := ps.linkAgent(req)
	if !linked {
		if info = ps.callerInfo(req); info == nil {
			var attached []*agentlink.ClientInfo
			for _, a := range ps.Agents() {
				attached = append(attached, &a.ClientInfo)
			}
			info = oneAgent(attached)
		}
	}
	if info == nil {
		return nil
	}
	return []string{info.Agent, info.Name}
}

// linkAgent is the agent of the links that presented the token req did, and
// whether any did.
func (ps *WorkspaceServer) linkAgent(req *mcp.CallToolRequest) (*agentlink.ClientInfo, bool) {
	if req == nil || req.Extra == nil {
		return nil, false
	}
	token, _ := strings.CutPrefix(req.Extra.Header.Get("Authorization"), "Bearer ")
	if !ps.isLinkToken(token) {
		return nil, false
	}
	var agents []*agentlink.ClientInfo
	for _, l := range ps.agentLinks() {
		if l.Token() == token {
			agents = append(agents, ps.reportedAgent(l.ID()))
		}
	}
	return oneAgent(agents), true
}

// oneAgent is the agent of infos, agentrq-ws and the unnamed left out, when
// all the others are one agent.
func oneAgent(infos []*agentlink.ClientInfo) *agentlink.ClientInfo {
	var only *agentlink.ClientInfo
	for _, info := range infos {
		if info == nil || isCLI(info) {
			continue
		}
		if only != nil && launchName(only) != launchName(info) {
			return nil
		}
		only = info
	}
	return only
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
