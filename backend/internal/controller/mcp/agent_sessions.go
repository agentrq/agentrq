// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// AgentSessionStore keeps the agent session each task of the workspace last
// ran on, across reconnects and restarts.
type AgentSessionStore interface {
	Get(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool)
	Save(ctx context.Context, taskID int64, s agentlink.Session) error
	SetTurn(ctx context.Context, taskID int64, running bool) error
	CutTurns(ctx context.Context, agent string) ([]int64, error)
	Choice(ctx context.Context, taskID int64, agent string) (agentlink.Choice, bool)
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

// AgentChoice is the model and reasoning level a task was created to run on
// with agent, false when it was created with no choice, or for another agent.
func (ps *WorkspaceServer) AgentChoice(ctx context.Context, taskID int64, agent string) (agentlink.Choice, bool) {
	if ps.agentSessions == nil {
		return agentlink.Choice{}, false
	}
	return ps.agentSessions.Choice(ctx, taskID, agent)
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

// HandleAgentSessionState tells the open pages that a task's session is being
// taken up again, or is ready for its turn. It is only ever live: a page
// opened meanwhile learns nothing, and the next turn's own signs take over.
func (ps *WorkspaceServer) HandleAgentSessionState(_ context.Context, _ string, taskID int64, state string) {
	ps.bus.Publish(ps.workspaceID, ps.userID, eventbus.Event{
		Type: "agent.session",
		Payload: map[string]any{
			"workspaceId": monoflake.ID(ps.workspaceID).String(),
			"taskId":      monoflake.ID(taskID).String(),
			"state":       state,
		},
	})
}

// MarkAgentTurn records a turn starting on a task's session, or ending.
// Best-effort: a mark not written only loses a cut turn's carrying on.
func (ps *WorkspaceServer) MarkAgentTurn(ctx context.Context, taskID int64, running bool) {
	if ps.agentSessions == nil {
		return
	}
	if err := ps.agentSessions.SetTurn(ctx, taskID, running); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Bool("running", running).Msg("could not mark the task's agent turn")
	}
}

// CutAgentTurns lists the ongoing tasks whose turn on agent's sessions was cut
// off before it could end, for the link linkID to carry on with. A task
// another attached link holds is still running there, not cut: a second
// gateway, or the old connection in its grace window, keeps it.
func (ps *WorkspaceServer) CutAgentTurns(ctx context.Context, linkID, agent string) []int64 {
	if ps.agentSessions == nil {
		return nil
	}
	ids, err := ps.agentSessions.CutTurns(ctx, agent)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not list the agent's cut turns")
	}
	links := ps.agentLinks()
	return slices.DeleteFunc(ids, func(taskID int64) bool {
		for _, l := range links {
			if owns, _ := l.Dispatch(taskID); owns && l.ID() != linkID {
				return true
			}
		}
		return false
	})
}
