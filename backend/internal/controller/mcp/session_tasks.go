// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"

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

// takenTask is the task a session last set ongoing itself, and the agent it
// named then (0: none).
type takenTask struct{ id, agentID int64 }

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

func (ps *WorkspaceServer) setSessionTask(sessID string, taskID int64) {
	if sessID == "" {
		return // every sessionless caller would read it back as its own
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	ps.sessionTasks[sessID] = taskID
}

// takeSessionTask puts a session on the task it set ongoing. No other session
// has that task any more, unless this one is only an agent's helper, such as
// agentrq-ws, which takes a task up for the agent.
func (ps *WorkspaceServer) takeSessionTask(req *mcp.CallToolRequest, t entity.Task) {
	sessID := sessionIDOf(req)
	if sessID == "" {
		return
	}
	taken := takenTask{id: t.ID, agentID: t.ChosenAgentID}
	if name := launchName(ps.callerInfo(req)); taken.agentID == 0 && name != "" && ps.agentSessions != nil {
		taken.agentID = ps.agentSessions.AgentID(name) // named a moment ago
	}
	agent := ps.sessionClient(sessID)
	ps.setSessionTask(sessID, t.ID)
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if agent != nil {
		maps.DeleteFunc(ps.sessionTaken, func(_ string, other takenTask) bool { return other.id == t.ID })
	}
	if ps.sessionTaken == nil {
		ps.sessionTaken = map[string]takenTask{}
	}
	ps.sessionTaken[sessID] = taken
}

// allowsAll reports whether a task's allow-all answers a session's request: the
// request names the task, or the session set it ongoing itself, and it is
// still open and with that agent. Any other task a request is shown on is a
// guess, or one the agent only passed by, and there the person is asked.
func (ps *WorkspaceServer) allowsAll(ctx context.Context, sessID string, p agentlink.PermissionRequest, t entity.Task) bool {
	if !t.AllowAllCommands {
		return false
	}
	if p.TaskID != "" {
		closed := t.Status == "completed" || t.Status == "rejected"
		return monoflake.IDFromBase62(p.TaskID).Int64() == t.ID && !closed && ps.notAnothers(sessID, t)
	}
	ps.sessionTasksMu.RLock()
	taken, ok := ps.sessionTaken[sessID]
	ps.sessionTasksMu.RUnlock()
	if ok {
		return taken.id == t.ID && isOpen(t) && (t.ChosenAgentID == 0 || t.ChosenAgentID == taken.agentID)
	}
	return ps.surelyStillOn(ctx, sessID, t)
}

// allowsAllRequest is allowsAll for a request already filed.
func (ps *WorkspaceServer) allowsAllRequest(ctx context.Context, requestID string, t entity.Task) bool {
	var p agentlink.PermissionRequest
	ps.requestParamsMu.RLock()
	if filed := ps.requestParams[requestID]; filed != nil {
		p = *filed
	}
	ps.requestParamsMu.RUnlock()
	return ps.allowsAll(ctx, ps.askedBy(requestID), p, t)
}

// surelyStillOn reports whether a session that set no task ongoing, as after a
// reconnect or a restart, can only be on t: t is ongoing, names its agent, and
// is the only such task, and no other session of that agent is attached.
// Without it a run left on allow-all would stop to ask after every restart.
func (ps *WorkspaceServer) surelyStillOn(ctx context.Context, sessID string, t entity.Task) bool {
	if t.Status != "ongoing" || !ps.names(sessID, t) || ps.attachedElsewhere(sessID, t.ChosenAgentID) {
		return false
	}
	ongoing, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing"}})
	return err == nil && !slices.ContainsFunc(ongoing, func(o entity.Task) bool { return o.ID != t.ID && ps.names(sessID, o) })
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

// replaceSessionTask is setSessionTask while the session is still on from (0:
// none), so a slow call never undoes a task taken up meanwhile.
func (ps *WorkspaceServer) replaceSessionTask(sessID string, from, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionTasks[sessID] == from {
		ps.sessionTasks[sessID] = taskID
	}
}

// followReply puts a session on the task it replied in when that is one its
// agent has open. A note on any other is not work on it.
func (ps *WorkspaceServer) followReply(ctx context.Context, sessID string, taskID int64) {
	from, ok := ps.mappedTask(sessID)
	if sessID == "" || ok && from == taskID {
		return
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return
	}
	if isOpen(t) && t.Assignee != "human" && ps.mayRun(ps.sessionClient(sessID), t) {
		ps.replaceSessionTask(sessID, from, taskID)
		return
	}
	ps.offerSessionTask(ctx, sessID, t)
}

// offerSessionTask gives a session whose own task is not open one its agent
// closed, was handed, or replied in once closed: with none, the next request
// would reach nobody. Never another attached agent's, and the human's only
// while it is ongoing or once the agent took it up, and with no ongoing one of
// the agent's own.
func (ps *WorkspaceServer) offerSessionTask(ctx context.Context, sessID string, t entity.Task) {
	if sessID == "" || !ps.notAnothers(sessID, t) {
		return
	}
	from, mapped := ps.mappedTask(sessID)
	if mapped {
		on, err := ps.getTask(ctx, from)
		if err != nil && !errors.Is(err, entity.ErrNotFound) {
			return
		}
		// One the agent took up is its own, whoever it is assigned to, until
		// it is handed to another agent here.
		if err == nil && isOpen(on) && ps.notAnothers(sessID, on) {
			return
		}
	} else if t.Status == "notstarted" {
		// After a reconnect, one still on a task may only be looking ahead.
		on, err := ps.fallbackTask(ctx, sessID)
		if err == nil && on.Status == "ongoing" && ps.names(sessID, on) {
			return
		}
	}
	if t.Assignee == "human" {
		own, err := ps.fallbackTask(ctx, sessID)
		if t.Status != "ongoing" && !ps.names(sessID, t) || err != nil && !errors.Is(err, entity.ErrNotFound) ||
			own.Assignee == "agent" && own.Status == "ongoing" && ps.mayRun(ps.sessionClient(sessID), own) {
			return
		}
	}
	ps.replaceSessionTask(sessID, from, t.ID)
}

// fallbackTask is the open task that a session on none most likely works on,
// ErrNotFound for none: an ongoing one naming its agent, else naming none, else
// the human's that the agent took up, which names it, else a blocked one,
// else one whose agent has gone. Never, when the session's agent is known, one
// another attached agent is on.
//
// It is a guess, so a task the agent names itself always beats it
// (offerSessionTask). It holds only while that task is ongoing, or an edit to
// another would send the next request there. Whichever it is counts as held
// (sessionsOn), or the task would be given to a second agent.
func (ps *WorkspaceServer) fallbackTask(ctx context.Context, sessID string) (entity.Task, error) {
	open, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}, Assignee: "agent"})
	if err != nil {
		return entity.Task{}, err
	}
	agent := ps.sessionClient(sessID)
	ongoing := func(t entity.Task) bool { return t.Status != "blocked" && ps.mayRun(agent, t) }
	ps.sessionTasksMu.RLock()
	before := ps.sessionGuesses[sessID]
	ps.sessionTasksMu.RUnlock()
	for _, likely := range []func(entity.Task) bool{
		func(t entity.Task) bool { return t.ID == before && ongoing(t) },
		func(t entity.Task) bool { return agent != nil && t.ChosenAgentID != 0 && ongoing(t) },
		ongoing,
	} {
		if i := slices.IndexFunc(open, likely); i >= 0 {
			ps.rememberGuess(sessID, open[i].ID)
			return open[i], nil
		}
	}
	humans, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}, Assignee: "human"})
	if err != nil {
		return entity.Task{}, err
	}
	if i := slices.IndexFunc(humans, func(t entity.Task) bool {
		return ps.names(sessID, t) || agent == nil && t.ChosenAgentID != 0 && t.Status == "ongoing"
	}); i >= 0 {
		ps.rememberGuess(sessID, humans[i].ID)
		return humans[i], nil
	}
	for _, likely := range []func(entity.Task) bool{
		func(t entity.Task) bool { return ps.mayRun(agent, t) },
		func(t entity.Task) bool { return !ps.agentAttached(t.ChosenAgentID) },
	} {
		if i := slices.IndexFunc(open, likely); i >= 0 {
			ps.rememberGuess(sessID, open[i].ID)
			return open[i], nil
		}
	}
	return entity.Task{}, entity.ErrNotFound
}

func (ps *WorkspaceServer) rememberGuess(sessID string, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if ps.sessionGuesses == nil {
		ps.sessionGuesses = map[string]int64{}
	}
	ps.sessionGuesses[sessID] = taskID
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
	for sessID, id := range ps.sessionGuesses {
		if _, mapped := ps.sessionTasks[sessID]; !mapped && id == taskID {
			on = append(on, sessID)
		}
	}
	return on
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
