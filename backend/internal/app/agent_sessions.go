// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// sessionNames files the agent, model and reasoning level a session runs on
// under their hashes, and reads a model and a level back.
type sessionNames interface {
	Register(ctx context.Context, a entity.TaskAgent) entity.TaskAgent
	AgentID(name string) int64
	Names(ctx context.Context, agentIDs, modelIDs []int64) (agents, models map[int64]string, err error)
	RegisterEffort(ctx context.Context, name string) int64
	Efforts(ctx context.Context, ids []int64) (map[int64]string, error)
}

// agentSessionStore keeps the agent session each task of a workspace last ran
// on, one per task. The row carries IDs; the names are filed once, by names.
type agentSessionStore struct {
	repo        base.Repository
	names       sessionNames
	workspaceID int64
	owner       string
}

// Get reads a task's session when agent ran it; false when it has none, it
// was another agent's, or it could not be read. A model or level whose name
// is no longer known comes back empty: the session is still worth taking up.
func (s agentSessionStore) Get(ctx context.Context, taskID int64, agent string) (agentlink.Session, bool) {
	m, err := s.repo.GetTaskAgentSession(ctx, taskID, s.workspaceID, monoflake.IDFromBase62(s.owner).Int64())
	if err != nil {
		if !errors.Is(err, base.ErrNotFound) {
			zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task's agent session")
		}
		return agentlink.Session{}, false
	}
	if m.AgentID != s.names.AgentID(agent) {
		return agentlink.Session{}, false
	}
	k := agentlink.Session{Agent: agent, SessionID: m.SessionID}
	if _, models, err := s.names.Names(ctx, nil, []int64{m.ModelID}); err == nil {
		k.Model = models[m.ModelID]
	}
	if efforts, err := s.names.Efforts(ctx, []int64{m.EffortID}); err == nil {
		k.Effort = efforts[m.EffortID]
	}
	return k, true
}

// Save writes or replaces a task's session.
func (s agentSessionStore) Save(ctx context.Context, taskID int64, a agentlink.Session) error {
	named := s.names.Register(ctx, entity.TaskAgent{Name: a.Agent, Model: a.Model})
	return s.repo.SaveTaskAgentSession(ctx, model.TaskAgentSession{ID: taskID, UpdatedAt: time.Now().UTC(),
		AgentID: named.ID, SessionID: a.SessionID, ModelID: named.ModelID, EffortID: s.names.RegisterEffort(ctx, a.Effort)},
		s.workspaceID, monoflake.IDFromBase62(s.owner).Int64())
}

// Choice reads the model and reasoning level a task was created to run on,
// when it was created for agent; false when it was not, or could not be read.
// A model or level whose name is no longer known comes back empty.
func (s agentSessionStore) Choice(ctx context.Context, taskID int64, agent string) (agentlink.Choice, bool) {
	m, err := s.repo.GetTaskRow(ctx, s.workspaceID, taskID, monoflake.IDFromBase62(s.owner).Int64())
	if err != nil {
		if !errors.Is(err, base.ErrNotFound) {
			zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task's chosen model")
		}
		return agentlink.Choice{}, false
	}
	if m.AgentID == 0 || m.AgentID != s.names.AgentID(agent) {
		return agentlink.Choice{}, false
	}
	var c agentlink.Choice
	if _, models, err := s.names.Names(ctx, nil, []int64{m.AgentModelID}); err == nil {
		c.Model = models[m.AgentModelID]
	}
	if efforts, err := s.names.Efforts(ctx, []int64{m.AgentEffortID}); err == nil {
		c.Effort = efforts[m.AgentEffortID]
	}
	return c, true
}

// AgentID is the id an agent's name is filed under, which is what a task
// names its agent by.
func (s agentSessionStore) AgentID(name string) int64 {
	return s.names.AgentID(name)
}

// NameTaskAgent records agent on a task that still names from (0: none yet).
func (s agentSessionStore) NameTaskAgent(ctx context.Context, taskID, from int64, agent string) error {
	named := s.names.Register(ctx, entity.TaskAgent{Name: agent})
	return s.repo.NameTaskAgent(ctx, taskID, s.workspaceID, monoflake.IDFromBase62(s.owner).Int64(), from, named.ID)
}

// SetTurn marks a turn started on a task's session, or ended.
func (s agentSessionStore) SetTurn(ctx context.Context, taskID int64, running bool) error {
	var startedAt *time.Time
	if running {
		now := time.Now().UTC()
		startedAt = &now
	}
	return s.repo.SetTaskAgentTurn(ctx, taskID, s.workspaceID, monoflake.IDFromBase62(s.owner).Int64(), startedAt)
}

// CutTurns lists the ongoing tasks whose turn on agent's session was cut off
// before it could end, the longest cut first.
func (s agentSessionStore) CutTurns(ctx context.Context, agent string) ([]int64, error) {
	return s.repo.ListCutTaskAgentTurns(ctx, s.workspaceID, monoflake.IDFromBase62(s.owner).Int64(), s.names.AgentID(agent))
}
