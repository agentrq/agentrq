// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	zlog "github.com/rs/zerolog/log"
)

// The task an MCP session is on. Claude Code's permission requests name no
// task, so this decides which one they belong to. Two things move it: the
// agent works on a task (sets it ongoing, or replies in one it has open), and,
// only while it has nothing open, a task of its own that passes through its
// hands (offerSessionTask). A session on none falls back to fallbackTask.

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

// replaceSessionTask is setSessionTask while the session is still on from (0:
// none), so what was looked up never undoes a task taken up meanwhile.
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
	if id, ok := ps.mappedTask(sessID); sessID == "" || ok && id == taskID {
		return
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return
	}
	if isOpen(t) && ps.isSessionAgents(sessID, t) {
		ps.setSessionTask(sessID, taskID)
		return
	}
	ps.offerSessionTask(ctx, sessID, t)
}

// offerSessionTask puts a session with nothing open on a task its agent closed,
// was handed, or replied in once closed: with none, the next request would
// reach nobody. Never on the human's task, or another attached agent's.
func (ps *WorkspaceServer) offerSessionTask(ctx context.Context, sessID string, t entity.Task) {
	if sessID == "" || !ps.isSessionAgents(sessID, t) {
		return
	}
	from, mapped := ps.mappedTask(sessID)
	if mapped {
		if on, err := ps.getTask(ctx, from); err == nil && isOpen(on) && ps.isSessionAgents(sessID, on) {
			return
		}
	} else if on, ok := ps.fallbackTask(ctx, sessID); ok && ps.isSure(sessID, on) {
		return
	}
	ps.replaceSessionTask(sessID, from, t.ID)
}

// fallbackTask is the open task of the agent's that a session on none most
// likely works on: one naming its agent, else one naming none, else one whose
// agent has gone. Never one another attached agent is on, nor the human's.
func (ps *WorkspaceServer) fallbackTask(ctx context.Context, sessID string) (entity.Task, bool) {
	open, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}, Assignee: "agent"})
	if err != nil {
		zlog.Warn().Err(err).Str("session_id", sessID).Msg("could not look up the task a session is on")
		return entity.Task{}, false
	}
	agent := ps.sessionClient(sessID)
	for _, likely := range []func(entity.Task) bool{
		func(t entity.Task) bool { return t.ChosenAgentID != 0 && ps.mayRun(agent, t) },
		func(t entity.Task) bool { return ps.mayRun(agent, t) },
		func(t entity.Task) bool { return !ps.agentAttached(t.ChosenAgentID) },
	} {
		if i := slices.IndexFunc(open, likely); i >= 0 {
			return open[i], true
		}
	}
	return entity.Task{}, false
}

// isSure reports whether a fallback task is one the session can be put on. A
// blocked one, or a gone agent's, may be old: it is only a guess.
func (ps *WorkspaceServer) isSure(sessID string, t entity.Task) bool {
	return t.Status != "blocked" && ps.mayRun(ps.sessionClient(sessID), t)
}

// isOpen reports whether a task is being worked on.
func isOpen(t entity.Task) bool { return t.Status == "ongoing" || t.Status == "blocked" }

// isSessionAgents reports whether a task is one for the session's agent: not
// the human's, nor one that names another agent attached here.
func (ps *WorkspaceServer) isSessionAgents(sessID string, t entity.Task) bool {
	return t.Assignee != "human" && (ps.mayRun(ps.sessionClient(sessID), t) || !ps.agentAttached(t.ChosenAgentID))
}

// mayRun reports whether a task names agent or none; any task does for an
// agent that is not known.
func (ps *WorkspaceServer) mayRun(agent *agentlink.ClientInfo, t entity.Task) bool {
	return agent == nil || ps.runsAgent(agent, t.ChosenAgentID)
}

// sessionClient is the agent behind a session: what it reported, the native
// agent that opened it for its tools, else its client's own name. nil when it
// is not known, or is agentrq-ws, which acts for any.
func (ps *WorkspaceServer) sessionClient(sessID string) *agentlink.ClientInfo {
	if reported := ps.reportedAgent(sessID); reported != nil || ps.mcpServer == nil {
		return reported
	}
	ps.streamingMu.RLock()
	token := ps.streamTokens[sessID]
	ps.streamingMu.RUnlock()
	for _, l := range ps.agentLinks() {
		if token != "" && l.Token() == token {
			return ps.reportedAgent(l.ID())
		}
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
