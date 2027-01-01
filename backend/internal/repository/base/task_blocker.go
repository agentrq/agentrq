// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// notHeld keeps the tasks no open blocker holds back. A link whose blocker is
// gone holds nothing.
const notHeld = "NOT EXISTS (SELECT 1 FROM task_blockers b JOIN tasks w ON w.id = b.blocker_id " +
	"WHERE b.task_id = tasks.id AND w.status <> 'completed')"

// blockerChain is every link reached from a task, following what it waits on.
// UNION, not UNION ALL: it ends even on a loop.
const blockerChain = "WITH RECURSIVE chain(task_id, blocker_id) AS (" +
	"SELECT task_id, blocker_id FROM task_blockers WHERE task_id = ? " +
	"UNION SELECT b.task_id, b.blocker_id FROM task_blockers b JOIN chain c ON b.task_id = c.blocker_id) " +
	"SELECT task_id, blocker_id FROM chain"

// blockersLockClass is the first key of the Postgres advisory lock
// lockBlockers takes, "blk" in ASCII; the second is the account's id, hashed.
const blockersLockClass = 0x626c6b

// lockBlockers has one change of an account's links run at a time, until tx
// ends: two at once could each miss the loop they close together. SQLite has
// one writer.
func lockBlockers(tx *gorm.DB, userID int64) error {
	if tx.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(CAST(? AS int), hashint8(?))", blockersLockClass, userID).Error
}

// addTaskBlockers has taskID wait on blockers; one it already waits on stays.
func addTaskBlockers(tx *gorm.DB, userID, taskID int64, blockers []int64, at time.Time) error {
	if len(blockers) == 0 {
		return nil
	}
	links := make([]model.TaskBlocker, len(blockers))
	for i, id := range blockers {
		links[i] = model.TaskBlocker{TaskID: taskID, BlockerID: id, UserID: userID, CreatedAt: at}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&links).Error
}

func (r *repository) ChangeTaskBlockers(ctx context.Context, t model.Task, add, remove []int64, limit int64) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := lockBlockers(tx, t.UserID); err != nil {
			return err
		}
		// A blocker moved to another account would hold this one back for good.
		if err := ownedStill(tx, t.UserID, t.WorkspaceID, add...); err != nil {
			return err
		}
		var stored model.Task
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "status").
			Where("id = ? AND workspace_id = ? AND user_id = ?", t.ID, t.WorkspaceID, t.UserID).Take(&stored).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := asRead(tx, t, stored); err != nil {
			return err
		}
		if len(remove) > 0 {
			if err := tx.Where("task_id = ? AND blocker_id IN ?", t.ID, remove).Delete(&model.TaskBlocker{}).Error; err != nil {
				return err
			}
		}
		for _, id := range add {
			var chain []model.TaskBlocker
			if err := tx.Raw(blockerChain, id).Scan(&chain).Error; err != nil {
				return err
			}
			if path := blockerPath(chain, id, t.ID); path != nil {
				return &dataerr.BlockerLoop{Path: append([]int64{t.ID}, path...)}
			}
		}
		if err := addTaskBlockers(tx, t.UserID, t.ID, add, time.Now()); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&model.TaskBlocker{}).Where("task_id = ?", t.ID).Count(&n).Error; err != nil {
			return err
		}
		if n > limit {
			return dataerr.ErrTooManyBlockers
		}
		return nil
	})
}

// blockerPath is the shortest way along links from from to to, both included;
// nil when there is none. A task is its own path.
func blockerPath(links []model.TaskBlocker, from, to int64) []int64 {
	next := map[int64][]int64{}
	for _, l := range links {
		next[l.TaskID] = append(next[l.TaskID], l.BlockerID)
	}
	prev := map[int64]int64{from: 0}
	for queue := []int64{from}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		if at == to {
			var path []int64
			for ; at != 0; at = prev[at] {
				path = append(path, at)
			}
			slices.Reverse(path)
			return path
		}
		for _, id := range next[at] {
			if _, seen := prev[id]; !seen {
				prev[id] = at
				queue = append(queue, id)
			}
		}
	}
	return nil
}

func (r *repository) ListTaskBlockers(ctx context.Context, userID, taskID int64) (blockedBy, blocks []model.Task, err error) {
	links := func() *gorm.DB {
		return r.conn(ctx).Select("tasks.id", "tasks.workspace_id", "tasks.title", "tasks.status").Where("tasks.user_id = ?", userID)
	}
	if err := links().Joins("JOIN task_blockers b ON b.blocker_id = tasks.id").Where("b.task_id = ?", taskID).
		Order("b.created_at, tasks.id").Find(&blockedBy).Error; err != nil {
		return nil, nil, err
	}
	if err := links().Joins("JOIN task_blockers b ON b.task_id = tasks.id").Where("b.blocker_id = ?", taskID).
		Order("b.created_at, tasks.id").Find(&blocks).Error; err != nil {
		return nil, nil, err
	}
	return blockedBy, blocks, nil
}

func (r *repository) ListWaitingTasks(ctx context.Context, blockerID int64) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Select("tasks.id", "tasks.workspace_id", "tasks.user_id").
		Joins("JOIN task_blockers b ON b.task_id = tasks.id").
		Where("b.blocker_id = ? AND tasks.status NOT IN ?", blockerID, finishedStatuses).
		Order("tasks.id").Find(&tasks).Error
	return tasks, err
}

func (r *repository) ListTaskRows(ctx context.Context, userID int64, ids []int64) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Select("id", "workspace_id", "status", "cron_schedule").
		Where("user_id = ? AND id IN ?", userID, ids).Find(&tasks).Error
	return tasks, err
}

func (r *repository) CountOpenBlockers(ctx context.Context, taskIDs []int64) (map[int64]int, error) {
	open := map[int64]int{}
	if len(taskIDs) == 0 {
		return open, nil
	}
	var rows []struct {
		TaskID int64
		Open   int
	}
	err := r.conn(ctx).Table("task_blockers b").Select("b.task_id, COUNT(*) AS open").
		Joins("JOIN tasks w ON w.id = b.blocker_id").
		Where("b.task_id IN ? AND w.status <> 'completed'", taskIDs).
		Group("b.task_id").Scan(&rows).Error
	for _, row := range rows {
		open[row.TaskID] = row.Open
	}
	return open, err
}
