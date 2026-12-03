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
	// AgentID is the id a task names an agent by: its name's.
	AgentID(name string) int64
	// NameTaskAgent records the agent that took up a task naming none.
	NameTaskAgent(ctx context.Context, taskID int64, agent string) error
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

// taskAgentID is the agent a task names, by its name's id; 0 when it names
// none or cannot be read, and then any agent may have it, as before tasks
// named theirs.
func (ps *WorkspaceServer) taskAgentID(ctx context.Context, taskID int64) int64 {
	if ps.agentSessions == nil || ps.getTask == nil {
		return 0
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return 0
	}
	return t.AgentID
}

// runsAgent reports whether an agent is the one agentID names, by the id it
// was started as or the name it gave: a task chosen in New Task is filed
// under the name. Every agent runs a task that names none.
func (ps *WorkspaceServer) runsAgent(info *agentlink.ClientInfo, agentID int64) bool {
	if agentID == 0 || ps.agentSessions == nil {
		return true
	}
	return info != nil && (ps.agentSessions.AgentID(info.Name) == agentID || ps.agentSessions.AgentID(info.Agent) == agentID)
}

// agentAttached reports whether the agent agentID names is attached here; a
// task naming none is anyone's, attached or not.
func (ps *WorkspaceServer) agentAttached(agentID int64) bool {
	if agentID == 0 || ps.agentSessions == nil {
		return true
	}
	return slices.ContainsFunc(ps.Agents(), func(a agentlink.AgentState) bool { return ps.runsAgent(&a.ClientInfo, agentID) })
}

// nameTaskAgent records the agent that took up a task, when the task names
// none, so its follow-ups go back to that agent rather than to whichever is
// free.
func (ps *WorkspaceServer) nameTaskAgent(ctx context.Context, taskID int64, agent string) {
	if ps.agentSessions == nil || agent == "" {
		return
	}
	if err := ps.agentSessions.NameTaskAgent(ctx, taskID, agent); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Str("agent", agent).Msg("could not record the agent that took up the task")
	}
}
