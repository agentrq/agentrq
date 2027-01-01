// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// ErrAgentRunning refuses a move of a workspace whose agent's process may
// still run: its token names the account the workspace would leave.
const ErrAgentRunning err = "an agent of the workspace is still running"

// movedRows are the tables whose rows follow a workspace to another account:
// user_id is set where workspace_id is the workspace's. A test fails on a
// table naming a workspace that is neither here, in leftRows nor in
// keptByMove.
var movedRows = []any{
	&model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.Telemetry{},
	&model.Memory{}, &model.Preset{}, &model.PushSubscription{},
}

// leftRows are the tables whose rows join a workspace to something its old
// account keeps, a machine, a skill, a doc, an event or a connection: a move
// deletes them.
var leftRows = []any{
	&model.WorkspaceSkill{}, &model.EventTrigger{}, &model.WorkflowStep{}, &model.PanoDocTask{},
	&model.ForkFolder{}, &model.SiteShare{}, &model.SiteShareEnd{},
	&model.SlackTaskThread{}, &model.SlackWorkspaceLink{}, &model.WorkspaceGitSync{},
}

// MoveWorkspace gives a workspace and its forks, with all that is theirs, to
// another account, in one transaction that check is asked in first. Every id
// stays, so files and links do too. What joins them to something the old
// account keeps goes (leftRows). It is ErrNotFound for a workspace that is not
// from's or an account that is not there, and ErrAgentRunning while an agent
// of one of them may run.
func (r *repository) MoveWorkspace(ctx context.Context, id, from, to int64, check AccountCheck) (model.MovedWorkspace, error) {
	var out model.MovedWorkspace
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		// Held, so it is not deleted meanwhile.
		if err := r.accounts().Lock(tx, to); err != nil {
			return err
		}
		if _, err := r.accounts().Get(tx, to); err != nil {
			return err
		}
		if err := check(tx); err != nil {
			return err
		}
		var err error
		out, err = moveWorkspace(tx, id, from, to)
		return err
	})
	if err != nil {
		return model.MovedWorkspace{}, err
	}
	return out, nil
}

func moveWorkspace(tx *gorm.DB, id, from, to int64) (model.MovedWorkspace, error) {
	out := model.MovedWorkspace{WorkspaceIDs: []int64{id}}
	// The parent is held first, as a new fork and a merge take them.
	if _, err := lockWorkspace(tx, id, from); err != nil {
		return out, err
	}
	var forks []int64
	if err := tx.Model(&model.Workspace{}).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("fork_of_id = ? AND user_id = ?", id, from).Order("id").Pluck("id", &forks).Error; err != nil {
		return out, err
	}
	ids := append(out.WorkspaceIDs, forks...)
	out.WorkspaceIDs = ids

	var running int64
	if err := tx.Model(&model.Session{}).Where("workspace_id IN ? AND status IN ? AND kind <> ?", ids, liveSessions, model.SessionKindACPLogin).
		Count(&running).Error; err != nil {
		return out, err
	}
	if running > 0 {
		return out, ErrAgentRunning
	}
	if err := tx.Where("workspace_id IN ?", ids).Find(&out.SlackLinks).Error; err != nil {
		return out, err
	}
	for _, m := range leftRows {
		if err := tx.Where("workspace_id IN ?", ids).Delete(freshModel(m)).Error; err != nil {
			return out, err
		}
	}
	// Read while the rows still say whose they are.
	if err := moveFlatAttachments(tx, ids, from, to); err != nil {
		return out, err
	}
	if err := moveAgentNotes(tx, ids, from, to); err != nil {
		return out, err
	}

	// UpdateColumn leaves updated_at alone, so nothing reorders.
	if err := tx.Model(&model.Workspace{}).Where("id IN ?", ids).UpdateColumn("user_id", to).Error; err != nil {
		return out, err
	}
	for _, m := range movedRows {
		if err := tx.Model(freshModel(m)).Where("workspace_id IN ?", ids).UpdateColumn("user_id", to).Error; err != nil {
			return out, err
		}
	}
	if err := deleteUnusedAgentNotes(tx, from); err != nil {
		return out, err
	}
	tasks := tx.Model(&model.Task{}).Select("id").Where("workspace_id IN ?", ids)
	if err := tx.Model(&model.Message{}).Where("task_id IN (?)", tasks).UpdateColumn("user_id", to).Error; err != nil {
		return out, err
	}
	// Its session is in a folder on a machine the old account keeps.
	if err := tx.Where("id IN (?)", tasks).Delete(&model.TaskAgentSession{}).Error; err != nil {
		return out, err
	}
	if err := moveBlockers(tx, tasks, to); err != nil {
		return out, err
	}
	// The event or workflow a task came of, or ends in, stays behind.
	if err := tx.Model(&model.Task{}).
		Where("workspace_id IN ? AND (trigger_id <> 0 OR event_id <> 0 OR workflow_id <> 0 OR completion_trigger_type <> 0)", ids).
		UpdateColumns(map[string]any{"trigger_id": 0, "event_id": 0, "workflow_id": 0, "workflow_depth": 0, "completion_trigger_type": 0}).Error; err != nil {
		return out, err
	}
	// So does the supervisor that delegated one.
	if err := tx.Model(&model.Task{}).Where("workspace_id IN ? AND created_by_workspace_id <> 0", ids).
		UpdateColumn("created_by_workspace_id", 0).Error; err != nil {
		return out, err
	}
	if err := moveIDResets(tx, ids, from, to); err != nil {
		return out, err
	}
	for _, w := range ids {
		if err := moveRollups(tx, w, to); err != nil {
			return out, err
		}
	}
	for _, w := range ids {
		if err := runHooks(hooks.workspaceMoved, func(f func(*gorm.DB, int64, int64, int64) error) error {
			return f(tx, w, from, to)
		}); err != nil {
			return out, err
		}
	}
	return out, nil
}

// moveBlockers gives what the moved tasks wait for to their new account. A
// task cannot wait for one it cannot see, so what joins one of them to a task
// that stays goes.
func moveBlockers(tx, tasks *gorm.DB, to int64) error {
	if err := tx.Where("(task_id IN (?) AND blocker_id NOT IN (?)) OR (blocker_id IN (?) AND task_id NOT IN (?))", tasks, tasks, tasks, tasks).
		Delete(&model.TaskBlocker{}).Error; err != nil {
		return err
	}
	return tx.Model(&model.TaskBlocker{}).Where("task_id IN (?)", tasks).UpdateColumn("user_id", to).Error
}

// moveAgentNotes files the notes the workspaces' tasks were handed with under
// the new account, whose id is part of a note's own.
func moveAgentNotes(tx *gorm.DB, ids []int64, from, to int64) error {
	var notes []model.AgentNote
	used := tx.Model(&model.Task{}).Select("agent_note_id").Where("workspace_id IN ? AND agent_note_id <> 0", ids)
	if err := tx.Where("user_id = ? AND id IN (?)", from, used).Find(&notes).Error; err != nil {
		return err
	}
	for _, old := range notes {
		note := old
		note.ID, note.UserID = model.AgentNoteID(to, old.Text), to
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&note).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Task{}).Where("workspace_id IN ? AND agent_note_id = ?", ids, old.ID).
			UpdateColumn("agent_note_id", note.ID).Error; err != nil {
			return err
		}
	}
	return nil
}

// moveFlatAttachments gives the new account the files of older releases that
// the workspaces' tasks name, each read by its account alone.
func moveFlatAttachments(tx *gorm.DB, ids []int64, from, to int64) error {
	var flat []string
	if err := tx.Model(&model.FlatAttachment{}).Where("user_id = ?", from).Pluck("id", &flat).Error; err != nil || len(flat) == 0 {
		return err
	}
	var tasks []model.Task
	if err := tx.Select("id", "parent_id", "attachments").Where("workspace_id IN ? AND attachments IS NOT NULL", ids).Find(&tasks).Error; err != nil {
		return err
	}
	var messages []model.Message
	if err := tx.Select("task_id", "attachments").Where("attachments IS NOT NULL AND task_id IN (?)", tx.Model(&model.Task{}).Select("id").Where("workspace_id IN ?", ids)).
		Find(&messages).Error; err != nil {
		return err
	}
	named := make(map[string]bool)
	for _, f := range namedFiles(tasks, messages) {
		named[f.ID] = true
	}
	flat = slices.DeleteFunc(flat, func(id string) bool { return !named[id] })
	for some := range slices.Chunk(flat, fileNamerBatch) {
		if err := tx.Model(&model.FlatAttachment{}).Where("id IN ?", some).UpdateColumn("user_id", to).Error; err != nil {
			return err
		}
	}
	return nil
}

// moveIDResets gives the new account the log of the workspaces' former ids,
// under which a file of theirs may still be kept.
func moveIDResets(tx *gorm.DB, ids []int64, from, to int64) error {
	for now := ids; len(now) > 0; {
		var old []int64
		if err := tx.Model(&model.WorkspaceIDReset{}).Where("new_id IN ? AND user_id = ?", now, from).Pluck("old_id", &old).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.WorkspaceIDReset{}).Where("new_id IN ? AND user_id = ?", now, from).UpdateColumn("user_id", to).Error; err != nil {
			return err
		}
		now = old
	}
	return nil
}

// moveRollups gives the account to the workspace's rollups. An account it was
// in before may have rows of it too, counted as it moved on, and the account
// is part of their unique key: they are added up.
func moveRollups(tx *gorm.DB, workspaceID, to int64) error {
	for _, table := range telemetryRollupTables {
		if err := tx.Exec("INSERT INTO "+table+" (period_start, user_id, workspace_id, action, sub_action_id, actor, count) "+
			"SELECT period_start, ?, workspace_id, action, sub_action_id, actor, SUM(count) FROM "+table+" WHERE workspace_id = ? AND user_id <> ? "+
			"GROUP BY period_start, workspace_id, action, sub_action_id, actor "+
			"ON CONFLICT (period_start, user_id, workspace_id, action, sub_action_id, actor) "+
			"DO UPDATE SET count = "+table+".count + excluded.count", to, workspaceID, to).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM "+table+" WHERE workspace_id = ? AND user_id <> ?", workspaceID, to).Error; err != nil {
			return err
		}
	}
	return giveTaskLatencyRollups(tx, workspaceID, to)
}
