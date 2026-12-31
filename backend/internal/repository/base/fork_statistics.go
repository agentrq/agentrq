// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// statisticsWorkspace is the workspace that counts what happens in id: a
// fork's parent, or id itself.
func statisticsWorkspace(tx *gorm.DB, id int64) (int64, error) {
	var parent []int64
	err := tx.Model(&model.Workspace{}).Where("id = ? AND fork_of_id <> 0", id).Pluck("fork_of_id", &parent).Error
	if err != nil || len(parent) == 0 {
		return id, err
	}
	return parent[0], nil
}

// lockFork reads a fork of parentID and holds both until tx ends, or is
// ErrNotFound. The parent is first, the order a change of its settings takes
// them in, and held so that two forks' latencies are never added to the same
// row at once; tasks can still be created in it meanwhile.
func lockFork(tx *gorm.DB, forkID, parentID int64) (model.Workspace, error) {
	var parent, fork model.Workspace
	err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id").Where("id = ?", parentID).Take(&parent).Error
	if err == nil {
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND fork_of_id = ?", forkID, parentID).Take(&fork).Error
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fork, ErrNotFound
	}
	return fork, err
}

// moveStatistics gives a workspace's statistics to another, inside tx: its
// telemetry, its closed tasks' latencies, and every rollup of the two.
func moveStatistics(tx *gorm.DB, fromID, toID int64) error {
	if err := moveTelemetry(tx, fromID, toID); err != nil {
		return err
	}
	if err := tx.Model(&model.TaskLatency{}).Where("workspace_id = ?", fromID).Update("workspace_id", toID).Error; err != nil {
		return err
	}
	return moveTaskLatencyRollups(tx, fromID, toID)
}

// hasStatistics is a workspace with a row of its own in any table
// moveStatistics moves.
const hasStatistics = "EXISTS (SELECT 1 FROM telemetries WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM hourly_telemetries WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM daily_telemetries WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM monthly_telemetries WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM task_latencies WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM hourly_task_latencies WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM daily_task_latencies WHERE workspace_id = workspaces.id)" +
	" OR EXISTS (SELECT 1 FROM monthly_task_latencies WHERE workspace_id = workspaces.id)"

// MoveForkStatistics gives its parent what each fork counted on its own,
// before forks counted for their parent. A fork at a time, held as a merge
// holds it, so instances starting together, or a merge, never add one twice;
// a run after the first finds nothing.
func (r *repository) MoveForkStatistics(ctx context.Context) (int, error) {
	var forks []model.Workspace
	if err := r.conn(ctx).Select("id", "fork_of_id").Where("fork_of_id <> 0").Where(hasStatistics).
		Order("id").Find(&forks).Error; err != nil {
		return 0, err
	}
	moved := 0
	for _, f := range forks {
		err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
			if _, err := lockFork(tx, f.ID, f.ForkOfID); err != nil {
				return err
			}
			return moveStatistics(tx, f.ID, f.ForkOfID)
		})
		if errors.Is(err, ErrNotFound) {
			continue // merged since it was listed
		}
		if err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}
