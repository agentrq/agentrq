// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// pausedStatus is a schedule, or an agent's task not begun, that waits until
// somebody starts it again. A status of its own, since a server from before it
// starts only "cron" and "notstarted".
const pausedStatus = "paused"

// theirs is a person's work. A task that names nobody it was made for, as a
// server from before that column writes it, goes by who created it.
const theirs = "made_for_user_id = ? OR changed_for_user_id = ? OR (made_for_user_id = 0 AND created_by_user_id = ?)"

// theirWork are account's tasks person made or changed last. A run that names
// nobody, as an older server makes them, goes by its schedule.
func theirWork(tx *gorm.DB, accountID, personID int64) *gorm.DB {
	schedules := tx.Model(&model.Task{}).Select("id").Where("user_id = ? AND cron_schedule <> ''", accountID).Where(theirs, personID, personID, personID)
	return tx.Model(&model.Task{}).Where("user_id = ?", accountID).
		Where(tx.Where(theirs, personID, personID, personID).
			Or("made_for_user_id = 0 AND changed_for_user_id = 0 AND created_by_user_id = 0 AND parent_id IN (?)", schedules))
}

// PauseTasksOf notes in tx that personID no longer works on accountID, and
// pauses what they made or changed last there and waits to be run: schedules,
// and agents' tasks not begun. It answers how many. In their own account it
// does nothing.
func PauseTasksOf(tx *gorm.DB, accountID, personID int64, at time.Time) (int64, error) {
	if personID == 0 || personID == accountID {
		return 0, nil
	}
	if err := holdPerson(tx, personID, true); err != nil {
		return 0, err
	}
	if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "member_user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"left_at"})}).
		Create(&model.AccountLeaver{UserID: accountID, MemberUserID: personID, LeftAt: at}).Error; err != nil {
		return 0, err
	}
	var paused int64
	// The schedules first: a run being made holds its schedule, so by the
	// second read it is there to be paused, or was never made.
	for _, waiting := range []*gorm.DB{
		tx.Where("status = ?", "cron"),
		tx.Where("status = ? AND assignee = ?", "notstarted", "agent"),
	} {
		var tasks []model.Task
		if err := theirWork(tx, accountID, personID).Where(waiting).Clauses(clause.Locking{Strength: "UPDATE"}).
			Order("id").Find(&tasks).Error; err != nil {
			return 0, err
		}
		for _, t := range tasks {
			from, err := currentTaskState(tx, t.ID, t.Status)
			if err != nil {
				return 0, err
			}
			t.Status, t.UpdatedAt = pausedStatus, at
			if err := tx.Model(&model.Task{ID: t.ID}).Select("Status", "UpdatedAt").Updates(&t).Error; err != nil {
				return 0, err
			}
			if err := recordTaskStateTransition(tx, t, from, model.TaskStateFromStatus(pausedStatus)); err != nil {
				return 0, err
			}
			paused++
		}
	}
	return paused, nil
}

// people are who made and who last changed what a request writes; 0 when
// nobody is known. gone says one of them no longer works on the account.
type people struct {
	created, changed int64
	gone             bool
}

// peopleBehind are the people behind the request tx's context carries, writing
// in accountID: the person themselves, or those of the task the asking agent
// is working on. Ask before holding a task: PauseTasksOf holds the person
// first.
func peopleBehind(tx *gorm.DB, accountID int64) (people, error) {
	ctx := tx.Statement.Context
	var by people
	if person := attribution.WorkOf(ctx); person != 0 {
		by.created, by.changed = person, person
	} else if workspaceID := attribution.Workspace(ctx); workspaceID != 0 {
		var at []model.Task
		if err := tx.Model(&model.Task{}).Select("made_for_user_id", "changed_for_user_id", "created_by_user_id").
			Where("workspace_id = ? AND status = ? AND assignee = ?", workspaceID, "ongoing", "agent").
			Order("updated_at DESC, id DESC").Limit(1).Find(&at).Error; err != nil {
			return by, err
		}
		if len(at) > 0 {
			by.created, by.changed = at[0].MadeFor(), at[0].ChangedForUserID
		}
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values([]int64{by.created, by.changed}))) {
		if id == 0 || id == accountID || by.gone {
			continue
		}
		if err := holdPerson(tx, id, false); err != nil {
			return by, err
		}
		var err error
		if by.gone, err = hasLeft(tx, accountID, id); err != nil {
			return by, err
		}
	}
	return by, nil
}

// personLockClass is the first key of the Postgres advisory lock holdPerson
// takes, "who" in ASCII; the second is the person's id, hashed.
const personLockClass = 0x77686f

// holdPerson has whoever notes that a person left, alone, wait for the writes
// made for them, and those for it: a task saved in between would be neither
// seen nor paused. SQLite has one writer.
func holdPerson(tx *gorm.DB, personID int64, alone bool) error {
	if tx.Name() != "postgres" {
		return nil
	}
	if alone {
		return tx.Exec("SELECT pg_advisory_xact_lock(CAST(? AS int), hashint8(?))", personLockClass, personID).Error
	}
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(CAST(? AS int), hashint8(?))", personLockClass, personID).Error
}

// hasLeft reports whether personID no longer works on accountID, not theirs.
func hasLeft(tx *gorm.DB, accountID, personID int64) (bool, error) {
	var n int64
	if err := tx.Model(&model.AccountLeaver{}).Where("user_id = ? AND member_user_id = ?", accountID, personID).Count(&n).Error; err != nil || n > 0 {
		return n > 0, err
	}
	err := tx.Model(&model.AccountDeletion{}).Where("user_id = ?", personID).Count(&n).Error
	return n > 0, err
}

// waits reports whether t runs by itself later: a schedule, or an agent's task
// not begun.
func waits(t model.Task) bool {
	return t.Status == "cron" || t.Status == "notstarted" && t.Assignee == "agent"
}

// namePeople writes on the new task t, its row in, who made it, and pauses it
// when they have left. A run brings its schedule's.
func namePeople(tx *gorm.DB, t *model.Task) error {
	if t.MadeForUserID != 0 || t.ChangedForUserID != 0 {
		return nil
	}
	by, err := peopleBehind(tx, t.UserID)
	if err != nil || by.created == 0 && by.changed == 0 {
		return err
	}
	t.MadeForUserID, t.ChangedForUserID = by.created, by.changed
	if by.gone && waits(*t) {
		t.Status = pausedStatus
	}
	return tx.Model(&model.Task{ID: t.ID}).Select("MadeForUserID", "ChangedForUserID", "Status").UpdateColumns(t).Error
}

// MemberAdded notes in tx that personID works on accountID again. What was
// paused as they left stays so.
func MemberAdded(tx *gorm.DB, accountID, personID int64) error {
	return tx.Where("user_id = ? AND member_user_id = ?", accountID, personID).Delete(&model.AccountLeaver{}).Error
}

// changesTask reports whether a write of columns changes a task itself, and
// not only its place in a list.
func changesTask(columns []string) bool {
	for _, c := range columns {
		if c != "UpdatedAt" && c != "SortOrder" {
			return true
		}
	}
	return false
}

// ListPausedTasks are the account's paused tasks, the longest paused first.
func (r *repository) ListPausedTasks(ctx context.Context, accountID int64, limit int) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Where("user_id = ? AND status = ?", accountID, pausedStatus).Order("updated_at, id").Limit(limit).Find(&tasks).Error
	return tasks, err
}

func (r *repository) CountPausedTasks(ctx context.Context, accountID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&model.Task{}).Where("user_id = ? AND status = ?", accountID, pausedStatus).Count(&n).Error
	return n, err
}

// CountTasksToPause is how many tasks PauseTasksOf would pause now.
func CountTasksToPause(tx *gorm.DB, accountID, personID int64) (int64, error) {
	if personID == 0 || personID == accountID {
		return 0, nil
	}
	var n int64
	err := theirWork(tx, accountID, personID).
		Where(tx.Where("status = ?", "cron").Or("status = ? AND assignee = ?", "notstarted", "agent")).Count(&n).Error
	return n, err
}

// StartPausedTasks starts the account's paused tasks ids again, as personID's
// from then on, and answers those it started. due is when a schedule is due
// from here.
func (r *repository) StartPausedTasks(ctx context.Context, accountID, personID int64, ids []int64, at time.Time, due func(cronSchedule string, dueAt int64) int64) ([]model.Task, error) {
	var started []model.Task
	err := r.change(ctx, func(tx *gorm.DB) error {
		started = nil
		var tasks []model.Task
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ? AND user_id = ? AND status = ?", ids, accountID, pausedStatus).Order("id").Find(&tasks).Error; err != nil {
			return err
		}
		for _, t := range tasks {
			t.Status, t.UpdatedAt = "notstarted", at
			t.MadeForUserID, t.ChangedForUserID = personID, personID
			if t.CronSchedule != "" {
				t.Status, t.CronDueAt = "cron", due(t.CronSchedule, t.CronDueAt)
			}
			if err := tx.Model(&model.Task{ID: t.ID}).
				Select("Status", "UpdatedAt", "MadeForUserID", "ChangedForUserID", "CronDueAt").Updates(&t).Error; err != nil {
				return err
			}
			if err := recordTaskStateTransition(tx, t, model.TaskStatePaused, model.TaskStateFromStatus(t.Status)); err != nil {
				return err
			}
			started = append(started, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return started, nil
}

// pauseEverywhere pauses in tx what personID has waiting in the accounts of
// others.
func pauseEverywhere(tx *gorm.DB, personID int64, at time.Time) error {
	if err := holdPerson(tx, personID, true); err != nil {
		return err
	}
	var accounts []int64
	if err := tx.Model(&model.Task{}).Distinct("user_id").
		Where("status IN ? AND user_id <> ?", []string{"cron", "notstarted"}, personID).
		Where(theirs, personID, personID, personID).
		Order("user_id").Pluck("user_id", &accounts).Error; err != nil {
		return err
	}
	for _, id := range accounts {
		if _, err := PauseTasksOf(tx, id, personID, at); err != nil {
			return err
		}
	}
	return nil
}

// accountOf is the account t is in, read when the caller named only the task;
// 0 for a task that is not there.
func accountOf(tx *gorm.DB, t model.Task) (int64, error) {
	if t.UserID != 0 {
		return t.UserID, nil
	}
	var ids []int64
	err := tx.Model(&model.Task{}).Where("id = ?", t.ID).Limit(1).Pluck("user_id", &ids).Error
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}
