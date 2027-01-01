// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ListTaskStateTransitions returns a task's status changes, oldest first.
func (r *repository) ListTaskStateTransitions(ctx context.Context, taskID int64) ([]model.TaskStateTransition, error) {
	var rows []model.TaskStateTransition
	err := r.conn(ctx).
		Where("task_id = ?", taskID).
		Order("created_at asc, id asc").
		Find(&rows).Error
	return rows, err
}

// ListTaskPersonIDs returns the people a task's messages and status changes
// name, each once or twice. Both reads go by the task's index.
func (r *repository) ListTaskPersonIDs(ctx context.Context, taskID int64) ([]int64, error) {
	var ids, changed []int64
	if err := r.conn(ctx).Model(&model.Message{}).Where("task_id = ? AND by_user_id <> 0", taskID).
		Distinct().Pluck("by_user_id", &ids).Error; err != nil {
		return nil, err
	}
	if err := r.conn(ctx).Model(&model.TaskStateTransition{}).Where("task_id = ? AND by_user_id <> 0", taskID).
		Distinct().Pluck("by_user_id", &changed).Error; err != nil {
		return nil, err
	}
	return append(ids, changed...), nil
}

// ListTaskHistories returns each task's transitions, oldest first, for a
// page of task cards: one query on the task_id index, and only the columns a
// card is built from (no user or workspace ids).
func (r *repository) ListTaskHistories(ctx context.Context, taskIDs []int64) (map[int64][]model.TaskStateTransition, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	var rows []model.TaskStateTransition
	if err := r.conn(ctx).Select("id, task_id, from_state, to_state, agent_id, agent_model_id, agent_effort_id, created_at").
		Where("task_id IN ?", taskIDs).
		Order("task_id asc, created_at asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64][]model.TaskStateTransition, len(taskIDs))
	for _, row := range rows {
		out[row.TaskID] = append(out[row.TaskID], row)
	}
	return out, nil
}

// ListLastTaskAgents returns, for each of the tasks whose history names an
// agent, the latest change that names one, with only its agent, model and
// reasoning level read.
func (r *repository) ListLastTaskAgents(ctx context.Context, taskIDs []int64) (map[int64]model.TaskStateTransition, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	latest := r.conn(ctx).Model(&model.TaskStateTransition{}).
		Select("MAX(id)").
		Where("task_id IN ? AND agent_id <> 0", taskIDs).
		Group("task_id")
	var rows []model.TaskStateTransition
	if err := r.conn(ctx).Select("task_id, agent_id, agent_model_id, agent_effort_id").Where("id IN (?)", latest).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int64]model.TaskStateTransition, len(rows))
	for _, row := range rows {
		out[row.TaskID] = row
	}
	return out, nil
}

// CreateAgents files agents' names in one statement. A name already filed is
// left as it is: the ID is the name's hash, so the row can only ever say the
// same thing.
func (r *repository) CreateAgents(ctx context.Context, agents []model.Agent) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&agents).Error
}

// CreateAgentModels files models' names, as CreateAgents files agents'.
func (r *repository) CreateAgentModels(ctx context.Context, models []model.AgentModel) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&models).Error
}

// ListAgents returns the agents with the given IDs, or every agent for nil.
func (r *repository) ListAgents(ctx context.Context, ids []int64) ([]model.Agent, error) {
	var rows []model.Agent
	err := byIDs(r.conn(ctx), ids).Find(&rows).Error
	return rows, err
}

// ListAgentModels returns the models with the given IDs, or every model for
// nil.
func (r *repository) ListAgentModels(ctx context.Context, ids []int64) ([]model.AgentModel, error) {
	var rows []model.AgentModel
	err := byIDs(r.conn(ctx), ids).Find(&rows).Error
	return rows, err
}

// CreateAgentEfforts files reasoning levels' names, as CreateAgents files
// agents'.
func (r *repository) CreateAgentEfforts(ctx context.Context, efforts []model.AgentEffort) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&efforts).Error
}

// ListAgentEfforts returns the reasoning levels with the given IDs, or every
// level for nil.
func (r *repository) ListAgentEfforts(ctx context.Context, ids []int64) ([]model.AgentEffort, error) {
	var rows []model.AgentEffort
	err := byIDs(r.conn(ctx), ids).Find(&rows).Error
	return rows, err
}

// CreateAgentModes files session modes' names, as CreateAgents files agents'.
func (r *repository) CreateAgentModes(ctx context.Context, modes []model.AgentMode) error {
	return r.conn(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&modes).Error
}

// ListAgentModes returns the session modes with the given IDs, or every mode
// for nil.
func (r *repository) ListAgentModes(ctx context.Context, ids []int64) ([]model.AgentMode, error) {
	var rows []model.AgentMode
	err := byIDs(r.conn(ctx), ids).Find(&rows).Error
	return rows, err
}

func byIDs(db *gorm.DB, ids []int64) *gorm.DB {
	if ids == nil {
		return db
	}
	return db.Where("id IN ?", ids)
}

// recordTaskStateTransition is the only writer of a task's history. A move
// into a closed state also records the task's latency, here rather than in
// the callers, so no path can close a task without it. The agent that made
// the change, if any, comes from the context, already registered, and so does
// the workspace it works for.
func recordTaskStateTransition(tx *gorm.DB, t model.Task, from, to model.TaskState) error {
	agent := attribution.AgentOf(tx.Statement.Context)
	if err := tx.Create(&model.TaskStateTransition{
		UserID:        t.UserID,
		WorkspaceID:   t.WorkspaceID,
		TaskID:        t.ID,
		FromState:     from,
		ToState:       to,
		AgentID:       agent.ID,
		AgentModelID:  agent.ModelID,
		AgentEffortID: agent.EffortID,
		ByWorkspaceID: attribution.Workspace(tx.Statement.Context),
		ByUserID:      attribution.Person(tx.Statement.Context),
	}).Error; err != nil {
		return err
	}
	if err := runHooks(hooks.taskChanged, func(f func(*gorm.DB, addon.Task) error) error { return f(tx, addOnTask(t)) }); err != nil {
		return err
	}
	if !isClosedTaskState(to) {
		return nil
	}
	return recordTaskLatency(tx, t)
}

// currentTaskState is the state the task's history last moved it to, or, for a
// task with no history yet, the one its status names. The two differ while the
// task needs input, which is a state of the history only.
func currentTaskState(tx *gorm.DB, taskID int64, status string) (model.TaskState, error) {
	var last model.TaskStateTransition
	err := tx.Where("task_id = ?", taskID).Order("created_at desc, id desc").Take(&last).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.TaskStateFromStatus(status), nil
	}
	return last.ToState, err
}

// hasRequestStatus reports whether a message's metadata carries a top-level
// status — the mark of a question to the human (a permission request, an
// elicitation) — so only those writes pay for syncNeedsInput.
func hasRequestStatus(metadata []byte) bool {
	if len(metadata) == 0 {
		return false
	}
	var m struct {
		Status *string `json:"status"`
	}
	return json.Unmarshal(metadata, &m) == nil && m.Status != nil
}

// needsInputLockClass is the first key of the Postgres advisory lock
// lockNeedsInput takes, "ask" in ASCII; the second is the task's id, hashed.
const needsInputLockClass = 0x61736b

// lockNeedsInput has one syncNeedsInput of a task run at a time, until tx
// ends: two cards answered at once would each count the other as pending. Not
// by the task's row, as the card is held already and a workspace's id reset
// takes the tasks before their messages. SQLite has one writer.
func lockNeedsInput(tx *gorm.DB, taskID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(CAST(? AS int), hashint8(?))", needsInputLockClass, taskID).Error
}

// syncNeedsInput records the task starting or ending a wait on the human: it
// needs input while any message in its thread is a question still pending.
// The task's status is never touched — needing input is a state of the history
// only, so nothing that reads the status behaves differently for it.
func syncNeedsInput(tx *gorm.DB, taskID int64) error {
	if err := lockNeedsInput(tx, taskID); err != nil {
		return err
	}
	var t model.Task
	err := tx.Select("id, user_id, workspace_id, status, title, created_at, updated_at").Where("id = ?", taskID).Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	current, err := currentTaskState(tx, taskID, t.Status)
	if err != nil {
		return err
	}

	var pending int64
	if err := tx.Model(&model.Message{}).
		Where("task_id = ?", taskID).
		Where(pendingRequestClause(tx)).
		Count(&pending).Error; err != nil {
		return err
	}

	switch {
	case pending > 0 && current != model.TaskStateNeedsInput && !isClosedTaskState(current):
		return recordTaskStateTransition(tx, t, current, model.TaskStateNeedsInput)
	case pending == 0 && current == model.TaskStateNeedsInput:
		return recordTaskStateTransition(tx, t, current, model.TaskStateFromStatus(t.Status))
	}
	return nil
}

// pendingRequestClause matches a message whose metadata's top-level status is
// "pending". Top-level on purpose: a plan's entries carry a status of their
// own, and a plan item still to do is not a question to anyone.
func pendingRequestClause(tx *gorm.DB) string {
	if tx.Dialector.Name() == "postgres" {
		return pgPendingRequest
	}
	return sqlitePendingRequest
}

const (
	pgPendingRequest     = "metadata->>'status' = 'pending'"
	sqlitePendingRequest = "json_valid(metadata) AND json_extract(metadata, '$.status') = 'pending'"
)

func isClosedTaskState(s model.TaskState) bool {
	return s == model.TaskStateCompleted || s == model.TaskStateRejected
}
