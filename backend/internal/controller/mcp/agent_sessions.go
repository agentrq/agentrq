// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	zlog "github.com/rs/zerolog/log"
)

// AgentSessionStore keeps the agent session each task of the workspace last
// ran on, across reconnects and restarts.
type AgentSessionStore interface {
	Get(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool)
	Save(ctx context.Context, taskID int64, s agentlink.Session) error
}

// SetAgentSessions gives the server where a native agent's sessions are
// kept. Called before the server is handed out, never after.
func (ps *WorkspaceServer) SetAgentSessions(store AgentSessionStore) {
	ps.agentSessions = store
}

// AgentSession is the session a task last ran on with agent, false when
// none is kept, or it was another agent's.
func (ps *WorkspaceServer) AgentSession(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool) {
	if ps.agentSessions == nil {
		return agentlink.Session{}, false
	}
	return ps.agentSessions.Get(ctx, taskID, agent)
}

// SaveAgentSession keeps the session a task runs on. Best-effort: a session
// not kept only costs the agent its context after the next restart.
func (ps *WorkspaceServer) SaveAgentSession(ctx context.Context, taskID int64, s agentlink.Session) {
	if ps.agentSessions == nil {
		return
	}
	if err := ps.agentSessions.Save(ctx, taskID, s); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not keep the task's agent session")
	}
}
