// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
)

// ErrAgentRunning refuses a move of a workspace whose agent's process may
// still run: its token names the account the workspace would leave.
const ErrAgentRunning err = "an agent of the workspace is still running"

// ErrTasksWait refuses one whose tasks wait on, or hold back, another
// workspace's: without the link a task would start before its time.
const ErrTasksWait err = "a task of the workspace waits on another workspace's, or holds one back"

// movedRows are the tables whose rows follow a workspace to another account:
// user_id is set where workspace_id is the workspace's. A test fails on a
// table naming a workspace that is neither here, in leftRows nor in
// keptByMove.
var movedRows = []any{
	&model.Task{}, &model.TaskStateTransition{}, &model.TaskLatency{}, &model.Telemetry{},
	&model.Memory{}, &model.Preset{}, &model.MergedWorkspace{},
}

// leftRows are the tables whose rows join a workspace to something its old
// account keeps, a machine, a skill, a doc, an event, a connection or the
// browsers it notifies, whoever's they are: a move deletes them.
var leftRows = []any{
	&model.WorkspaceSkill{}, &model.EventTrigger{}, &model.WorkflowStep{},
	&model.ForkFolder{}, &model.SiteShare{}, &model.SiteShareEnd{},
	&model.SlackTaskThread{}, &model.SlackWorkspaceLink{}, &model.WorkspaceGitSync{}, &model.PushSubscription{},
}

// MoveWorkspace gives a workspace and its forks, with all that is theirs, to
// another account, in one transaction that check is asked in first. Every id
// stays, so files and links do too. What joins them to something the old
// account keeps goes (leftRows). It is ErrNotFound for a workspace that is not
// from's or an account that is not there, ErrAgentRunning while an agent of one
// of them may run, and ErrTasksWait while a task of theirs and another's wait
// on each other. body is the text a task has once it publishes no event.
func (r *repository) MoveWorkspace(ctx context.Context, id, from, to int64, check AccountCheck, body func(taskID int64, body string) string) (model.MovedWorkspace, error) {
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
		out, err = moveWorkspace(tx, id, from, to, body)
		return err
	})
	if err != nil {
		return model.MovedWorkspace{}, err
	}
	return out, nil
}

func moveWorkspace(tx *gorm.DB, id, from, to int64, body func(taskID int64, body string) string) (model.MovedWorkspace, error) {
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
	var waiting int64
	if err := tx.Table("task_blockers AS b").Joins("JOIN tasks AS t ON t.id = b.task_id").Joins("JOIN tasks AS w ON w.id = b.blocker_id").
		Where("(t.workspace_id IN ?) <> (w.workspace_id IN ?) AND t.status NOT IN ? AND w.status <> 'completed'", ids, ids, finishedStatuses).
		Count(&waiting).Error; err != nil {
		return out, err
	}
	if waiting > 0 {
		return out, ErrTasksWait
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
	if err := tx.Model(&model.Workspace{}).Where("id IN ?", ids).
		UpdateColumns(map[string]any{"user_id": to, "moved_at": time.Now().UTC()}).Error; err != nil {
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
	// By the task: the workspace such a link names is the one it was made in,
	// which the task may have left.
	if err := tx.Where("task_id IN (?)", tasks).Delete(&model.PanoDocTask{}).Error; err != nil {
		return out, err
	}
	// Those an import is still fetching arrive where their task is.
	if err := tx.Model(&model.AccountImportFile{}).Where("task_id IN (?)", tasks).UpdateColumn("user_id", to).Error; err != nil {
		return out, err
	}
	if err := forgetEvents(tx, ids, body); err != nil {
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
	// After the hooks: an issue a task worked on does not follow its restart.
	return out, restartTasks(tx, ids)
}

// forgetEvents takes the word to publish an event that stays behind out of the
// tasks: an event of the new account may have its name. Out of the finished ones
// too, which an answer starts again.
func forgetEvents(tx *gorm.DB, ids []int64, body func(taskID int64, body string) string) error {
	var tasks []model.Task
	if err := tx.Select("id", "body").Where("workspace_id IN ? AND (event_id <> 0 OR workflow_id <> 0)", ids).
		Find(&tasks).Error; err != nil {
		return err
	}
	for _, t := range tasks {
		if now := body(t.ID, t.Body); now != t.Body {
			if err := tx.Model(&model.Task{}).Where("id = ?", t.ID).UpdateColumn("body", now).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// restartTasks has the tasks the old account's agent was at wait for the new
// one's, as a task moved by itself does: nothing of them waits on a person, and
// an ongoing one is not started.
func restartTasks(tx *gorm.DB, ids []int64) error {
	open := func() *gorm.DB {
		return tx.Model(&model.Task{}).Where("workspace_id IN ? AND status NOT IN ?", ids, finishedStatuses)
	}
	var asking []int64
	if err := tx.Model(&model.Message{}).Where("task_id IN (?)", open().Select("id")).Where(waitingCardClause(tx)).
		Distinct().Order("task_id").Pluck("task_id", &asking).Error; err != nil {
		return err
	}
	for _, id := range asking {
		if _, err := closeWaitingCards(tx, id, cardMovedAway); err != nil {
			return err
		}
		if err := syncNeedsInput(tx, id); err != nil {
			return err
		}
	}
	if err := tx.Model(&model.ToolCall{}).Where("task_id IN (?) AND status = ?", open().Select("id"), "pending").
		UpdateColumn("status", "cancelled").Error; err != nil {
		return err
	}
	var ongoing []model.Task
	if err := open().Where("status = ? AND assignee = ?", "ongoing", "agent").Order("id").Find(&ongoing).Error; err != nil {
		return err
	}
	for _, t := range ongoing {
		from, err := currentTaskState(tx, t.ID, t.Status)
		if err != nil {
			return err
		}
		t.Status, t.UpdatedAt = "notstarted", time.Now()
		if err := tx.Model(&model.Task{}).Where("id = ?", t.ID).UpdateColumns(map[string]any{"status": t.Status, "updated_at": t.UpdatedAt}).Error; err != nil {
			return err
		}
		if err := recordTaskStateTransition(tx, t, from, model.TaskStateFromStatus(t.Status)); err != nil {
			return err
		}
	}
	return nil
}

// ownedStill is ErrNotFound when the workspace, or one that a task of tasks is
// in, is another account's by now: it was moved since the caller read it. It is
// asked before tx writes what names the two and holds them until tx ends: a
// move under way is waited for, and one that comes after finds what was
// written. What is not there is not asked about.
func ownedStill(tx *gorm.DB, userID, workspaceID int64, tasks ...int64) error {
	if tx.Name() == "sqlite" {
		// The one writer first: a transaction that reads before it writes is
		// refused while another writes.
		if err := tx.Model(&model.Workspace{}).Where("1 = 0").UpdateColumn("user_id", 0).Error; err != nil {
			return err
		}
	}
	q := tx.Model(&model.Workspace{}).Clauses(clause.Locking{Strength: "KEY SHARE"})
	if len(tasks) == 0 {
		q = q.Where("id = ?", workspaceID)
	} else {
		q = q.Where("id = ? OR id IN (SELECT workspace_id FROM tasks WHERE id IN ?)", workspaceID, tasks)
	}
	var held []model.Workspace
	if err := q.Select("id", "user_id").Order("id").Find(&held).Error; err != nil {
		return err
	}
	there := false
	for _, w := range held {
		if w.UserID != userID {
			return ErrNotFound
		}
		there = there || w.ID == workspaceID
	}
	if there {
		return nil
	}
	// Merged into another since: what was written would be in none.
	var merged int64
	err := tx.Model(&model.MergedWorkspace{}).Where("other_id = ?", workspaceID).Count(&merged).Error
	if err == nil && merged > 0 {
		err = ErrNotFound
	}
	return err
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
// the workspaces' tasks name, each read by its account alone. One that a task
// left behind names too stays readable there.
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
	if len(flat) == 0 {
		return nil
	}
	left, err := listFiles(tx, from, func(q *gorm.DB) *gorm.DB { return q.Where("tasks.workspace_id NOT IN ?", ids) })
	if err != nil {
		return err
	}
	flat = slices.DeleteFunc(flat, func(id string) bool {
		return slices.ContainsFunc(left, func(f model.TaskAttachment) bool { return f.ID == id })
	})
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
