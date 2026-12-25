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
// task, so this decides which one they belong to. Only the agent taking a task
// up moves it.

func sessionIDOf(req *mcp.CallToolRequest) string {
	if req == nil || req.GetSession() == nil {
		return ""
	}
	return req.GetSession().ID()
}

// openAgentTask reports whether a task is the agent's and being worked on.
func openAgentTask(t entity.Task) bool {
	return t.Assignee != "human" && (t.Status == "ongoing" || t.Status == "blocked")
}

func (ps *WorkspaceServer) setSessionTask(sessID string, taskID int64) {
	if sessID == "" {
		return // every sessionless caller would read it back as its own
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	ps.sessionTasks[sessID] = taskID
}

// setSessionTaskIfNone is setSessionTask for a task that was looked up, which
// must not undo one taken up meanwhile.
func (ps *WorkspaceServer) setSessionTaskIfNone(sessID string, taskID int64) {
	if sessID == "" {
		return
	}
	ps.sessionTasksMu.Lock()
	defer ps.sessionTasksMu.Unlock()
	if _, ok := ps.sessionTasks[sessID]; !ok {
		ps.sessionTasks[sessID] = taskID
	}
}

func (ps *WorkspaceServer) mappedTask(sessID string) (int64, bool) {
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	id, ok := ps.sessionTasks[sessID]
	return id, ok
}

// currentTask is the task a session is on: the one it took up, else (a new
// session, a restart) the agent's open task in the database. That is its own
// or an unnamed one, else one whose agent has gone; never one that another
// attached agent is on, nor the human's.
func (ps *WorkspaceServer) currentTask(ctx context.Context, sessID string) (int64, bool) {
	if id, ok := ps.mappedTask(sessID); ok {
		return id, true
	}
	open, err := ps.listTasks(ctx, ListTasksFilter{Status: []string{"ongoing", "blocked"}, Assignee: "agent"})
	if err != nil {
		zlog.Warn().Err(err).Str("session_id", sessID).Msg("could not look up the task a session is on")
		return 0, false
	}
	agent := ps.sessionClient(sessID)
	i := slices.IndexFunc(open, func(t entity.Task) bool { return ps.mayRun(agent, t) })
	if i < 0 {
		i = slices.IndexFunc(open, func(t entity.Task) bool { return !ps.agentAttached(t.ChosenAgentID) })
	}
	if i < 0 {
		return 0, false
	}
	return open[i].ID, true
}

// sessionClient is the agent behind a session; nil when it is not known, or is
// agentrq-ws, which acts for any.
func (ps *WorkspaceServer) sessionClient(sessID string) *agentlink.ClientInfo {
	if reported := ps.reportedAgent(sessID); reported != nil || ps.mcpServer == nil {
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

// mayRun reports whether a task is agent's own or names none; any is, for an
// agent that is not known.
func (ps *WorkspaceServer) mayRun(agent *agentlink.ClientInfo, t entity.Task) bool {
	return agent == nil || ps.runsAgent(agent, t.ChosenAgentID)
}

// hasOngoing reports whether a session on no task has one ongoing to go back
// to. A blocked one, or a gone agent's, is no sign the agent is on it.
func (ps *WorkspaceServer) hasOngoing(ctx context.Context, sessID string) bool {
	ongoing, err := ps.ongoingTasks(ctx, 0)
	agent := ps.sessionClient(sessID)
	return err == nil && slices.ContainsFunc(ongoing, func(t entity.Task) bool { return ps.mayRun(agent, t) })
}

// onOpenTask reports whether a session is on a task still being worked on, and
// not handed to another agent here since.
func (ps *WorkspaceServer) onOpenTask(ctx context.Context, sessID string) bool {
	id, ok := ps.mappedTask(sessID)
	if !ok {
		return ps.hasOngoing(ctx, sessID)
	}
	t, err := ps.getTask(ctx, id)
	return err == nil && openAgentTask(t) &&
		(ps.mayRun(ps.sessionClient(sessID), t) || !ps.agentAttached(t.ChosenAgentID))
}

// followReply moves a session to the task it replied in, when that is another
// the agent has open. A note on the human's task or a closed one is not work.
func (ps *WorkspaceServer) followReply(ctx context.Context, sessID string, taskID int64) {
	if id, ok := ps.mappedTask(sessID); sessID == "" || ok && id == taskID {
		return
	}
	t, err := ps.getTask(ctx, taskID)
	switch {
	case err != nil || t.Assignee == "human":
	case openAgentTask(t):
		ps.setSessionTask(sessID, taskID)
	case t.Status == "completed" || t.Status == "rejected":
		ps.keepClosedTask(ctx, sessID, taskID)
	}
}

// keepClosedTask puts a session that is on no task on a closed one of the
// agent's, when it has none ongoing: a request it makes next would otherwise
// have no task, and reach nobody.
func (ps *WorkspaceServer) keepClosedTask(ctx context.Context, sessID string, taskID int64) {
	if _, ok := ps.mappedTask(sessID); sessID == "" || ok || ps.hasOngoing(ctx, sessID) {
		return
	}
	ps.setSessionTaskIfNone(sessID, taskID)
}
