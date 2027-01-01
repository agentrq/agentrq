// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Names files the agent, model and reasoning level a session runs on under
// their hashes, and reads a model and a level back: the taskagent controller.
type Names interface {
	Register(ctx context.Context, a entity.TaskAgent) entity.TaskAgent
	AgentID(name string) int64
	Names(ctx context.Context, agentIDs, modelIDs []int64) (agents, models map[int64]string, err error)
	RegisterEffort(ctx context.Context, name string) int64
	Efforts(ctx context.Context, ids []int64) (map[int64]string, error)
	Modes(ctx context.Context, ids []int64) (map[int64]string, error)
}

// Sessions keeps the agent session each task of the workspace last ran on,
// one per task. The row carries IDs; the names are filed once, by Names.
type Sessions struct{ c Controller }

// Sessions is the workspace's agent sessions.
func (c Controller) Sessions() Sessions { return Sessions{c: c} }

// Get reads a task's session when agent ran it; false when it has none, or it
// was another agent's. A model or level whose name is no longer known comes
// back empty: the session is still worth taking up.
func (s Sessions) Get(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool, error) {
	m, err := s.c.Repo.GetTaskAgentSession(ctx, taskID, s.c.workspaceID, s.c.uid())
	if errors.Is(err, base.ErrNotFound) {
		return agentlink.Session{}, false, nil
	}
	if err != nil || m.AgentID != s.c.Names.AgentID(agent) {
		return agentlink.Session{}, false, err
	}
	k := agentlink.Session{Agent: agent, SessionID: m.SessionID}
	if _, models, err := s.c.Names.Names(ctx, nil, []int64{m.ModelID}); err == nil {
		k.Model = models[m.ModelID]
	}
	if efforts, err := s.c.Names.Efforts(ctx, []int64{m.EffortID}); err == nil {
		k.Effort = efforts[m.EffortID]
	}
	return k, true, nil
}

// Save writes or replaces a task's session.
func (s Sessions) Save(ctx context.Context, taskID int64, a agentlink.Session) error {
	named := s.c.Names.Register(ctx, entity.TaskAgent{Name: a.Agent, Model: a.Model})
	return s.c.Repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: taskID, UpdatedAt: time.Now().UTC(),
		AgentID: named.ID, SessionID: a.SessionID, ModelID: named.ModelID, EffortID: s.c.Names.RegisterEffort(ctx, a.Effort)},
		s.c.workspaceID, s.c.uid())
}

// Choice reads the model, reasoning level and mode a task was created to run on,
// when it was created for agent; false when it was not, or could not be read.
// A model or level whose name is no longer known comes back empty.
func (s Sessions) Choice(ctx context.Context, taskID int64, agent string) (agentlink.Choice, bool) {
	m, err := s.c.Repo.GetTaskRow(ctx, s.c.workspaceID, taskID, s.c.uid())
	if err != nil {
		if !errors.Is(err, base.ErrNotFound) {
			zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task's chosen model")
		}
		return agentlink.Choice{}, false
	}
	if m.AgentID == 0 || m.AgentID != s.c.Names.AgentID(agent) {
		return agentlink.Choice{}, false
	}
	var c agentlink.Choice
	if _, models, err := s.c.Names.Names(ctx, nil, []int64{m.AgentModelID}); err == nil {
		c.Model = models[m.AgentModelID]
	}
	if efforts, err := s.c.Names.Efforts(ctx, []int64{m.AgentEffortID}); err == nil {
		c.Effort = efforts[m.AgentEffortID]
	}
	if modes, err := s.c.Names.Modes(ctx, []int64{m.AgentModeID}); err == nil {
		c.Mode = modes[m.AgentModeID]
	}
	return c, true
}

// AgentID is the id an agent's name is filed under, which is what a task
// names its agent by.
func (s Sessions) AgentID(name string) int64 {
	return s.c.Names.AgentID(name)
}

// NameTaskAgent records agent on a task that still names from (0: none yet).
func (s Sessions) NameTaskAgent(ctx context.Context, taskID, from int64, agent string) error {
	named := s.c.Names.Register(ctx, entity.TaskAgent{Name: agent})
	return s.c.Repo.NameTaskAgent(ctx, taskID, s.c.workspaceID, s.c.uid(), from, named.ID)
}

// SetTurn marks a turn started at at on a task's session, or with a zero at
// ended, and reports whether the task has a session to mark.
func (s Sessions) SetTurn(ctx context.Context, taskID int64, at time.Time) (bool, error) {
	var startedAt *time.Time
	if !at.IsZero() {
		at = at.UTC()
		startedAt = &at
	}
	return s.c.Repo.SetTaskAgentTurn(ctx, taskID, s.c.workspaceID, s.c.uid(), startedAt)
}

// CutTurns lists the ongoing tasks whose turn on agent's session was cut off
// before it could end, the longest cut first.
func (s Sessions) CutTurns(ctx context.Context, agent string) ([]agentlink.CutTurn, error) {
	return turnsOf(s.c.Repo.ListCutTaskAgentTurns(ctx, s.c.workspaceID, s.c.uid(), s.c.Names.AgentID(agent)))
}

// MovableTurns lists the turns on agent's sessions that another connection may
// take over while they run, whatever status the agent has set in them.
func (s Sessions) MovableTurns(ctx context.Context, agent string) ([]agentlink.CutTurn, error) {
	return turnsOf(s.c.Repo.ListMovableTaskAgentTurns(ctx, s.c.workspaceID, s.c.uid(), s.c.Names.AgentID(agent)))
}

func turnsOf(rows []model.TaskAgentSession, err error) ([]agentlink.CutTurn, error) {
	turns := make([]agentlink.CutTurn, 0, len(rows))
	for _, m := range rows {
		turns = append(turns, MarkedTurn(m))
	}
	return turns, err
}

// MarkedTurn is the turn marked on a session.
func MarkedTurn(m model.TaskAgentSession) agentlink.CutTurn {
	t := agentlink.CutTurn{TaskID: m.ID, StartedAt: *m.TurnStartedAt, CarryOns: m.CarryOns, Asked: m.Asked}
	if m.CarriedOnAt != nil {
		t.CarriedOnAt = *m.CarriedOnAt
	}
	if m.PromptedAt != nil {
		t.PromptedAt = *m.PromptedAt
	}
	return t
}

// MarkedTurns lists every turn marked in the workspace, and whose it is.
func (s Sessions) MarkedTurns(ctx context.Context) ([]agentlink.MarkedTurn, error) {
	rows, err := s.c.Repo.ListMarkedTaskAgentTurns(ctx, s.c.workspaceID, s.c.uid())
	marked := make([]agentlink.MarkedTurn, 0, len(rows))
	for _, m := range rows {
		marked = append(marked, agentlink.MarkedTurn{Turn: MarkedTurn(m), AgentID: m.AgentID})
	}
	return marked, err
}

// Turn is the turn marked on a task's session, false when none is.
func (s Sessions) Turn(ctx context.Context, taskID int64) (agentlink.CutTurn, bool, error) {
	m, err := s.c.Repo.GetTaskAgentSession(ctx, taskID, s.c.workspaceID, s.c.uid())
	if errors.Is(err, base.ErrNotFound) {
		return agentlink.CutTurn{}, false, nil
	}
	if err != nil || m.TurnStartedAt == nil {
		return agentlink.CutTurn{}, false, err
	}
	return MarkedTurn(m), true, nil
}

// TakeOver moves the running turn t to the caller, false when it is not the
// caller's to take: it ended, or somebody else took it or carried it on.
func (s Sessions) TakeOver(ctx context.Context, t agentlink.CutTurn) (bool, error) {
	return s.c.Repo.TakeOverTaskAgentTurn(ctx, t.TaskID, s.c.workspaceID, s.c.uid(), t.StartedAt.UTC(), t.CarryOns)
}

// EndTurn marks the turn t ended, false when it is not the turn marked.
func (s Sessions) EndTurn(ctx context.Context, t agentlink.CutTurn) (bool, error) {
	return s.c.Repo.EndTaskAgentTurn(ctx, t.TaskID, s.c.workspaceID, s.c.uid(), t.StartedAt.UTC(), t.CarryOns)
}

// StartQuestion marks the server's own question, asked at at, as the turn
// running on a task's session, false when it is not the caller's to ask.
func (s Sessions) StartQuestion(ctx context.Context, taskID int64, at time.Time) (bool, error) {
	return s.c.Repo.StartTaskAgentQuestion(ctx, taskID, s.c.workspaceID, s.c.uid(), at.UTC())
}

// TurnCalls are the rows of the calls the agent made in the turn t, by its own
// id for each.
func (s Sessions) TurnCalls(ctx context.Context, t agentlink.CutTurn) (map[string][]agentlink.TakenCall, error) {
	rows, err := s.c.Repo.ListTurnToolCalls(ctx, t.TaskID, s.c.workspaceID, t.Since().UTC())
	calls := make(map[string][]agentlink.TakenCall, len(rows))
	for _, r := range rows {
		calls[r.CallID] = append(calls[r.CallID], agentlink.TakenCall{Row: r.ID, Status: r.Status, ToolName: r.ToolName, Description: r.Description, InputPreview: r.InputPreview})
	}
	return calls, err
}

// StartCarryOn counts a carry-on of the cut turn t, false when it is not to
// be run: the turn has ended since, or somebody else took it.
func (s Sessions) StartCarryOn(ctx context.Context, t agentlink.CutTurn, at time.Time) (bool, error) {
	return s.c.Repo.StartTaskAgentCarryOn(ctx, t.TaskID, s.c.workspaceID, s.c.uid(), t.StartedAt, t.CarryOns, at.UTC())
}

// RaiseCarryOns counts a cut turn's carry-ons as at least atLeast.
func (s Sessions) RaiseCarryOns(ctx context.Context, taskID int64, atLeast int) error {
	return s.c.Repo.RaiseTaskAgentCarryOns(ctx, taskID, s.c.workspaceID, s.c.uid(), atLeast)
}
