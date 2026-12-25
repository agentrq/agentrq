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
	i := slices.IndexFunc(open, func(t entity.Task) bool { return agent == nil || ps.runsAgent(agent, t.ChosenAgentID) })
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

// onOpenTask reports whether the task a session is on is still being worked on.
func (ps *WorkspaceServer) onOpenTask(ctx context.Context, sessID string) bool {
	id, ok := ps.currentTask(ctx, sessID)
	if !ok {
		return false
	}
	t, err := ps.getTask(ctx, id)
	return err == nil && openAgentTask(t)
}

// followReply moves a session to the task it replied in, when that is another
// the agent has open. A note on the human's task or a closed one is not work.
func (ps *WorkspaceServer) followReply(ctx context.Context, sessID string, taskID int64) {
	if id, ok := ps.mappedTask(sessID); sessID == "" || ok && id == taskID {
		return
	}
	if t, err := ps.getTask(ctx, taskID); err == nil && openAgentTask(t) {
		ps.setSessionTask(sessID, taskID)
	}
}

// keepClosedTask puts a session that is on no task on the one it just closed,
// when nothing else is open: a request it makes next would otherwise have no
// task, and reach nobody.
func (ps *WorkspaceServer) keepClosedTask(ctx context.Context, sessID, from string, t entity.Task) {
	was := t
	was.Status = from
	if sessID == "" || !openAgentTask(was) {
		return
	}
	if _, ok := ps.currentTask(ctx, sessID); !ok {
		ps.setSessionTaskIfNone(sessID, t.ID)
	}
}
