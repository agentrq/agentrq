// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

const (
	// finishedTasksBatch is how many finished tasks one query lists.
	finishedTasksBatch = 100
	// maxFinishedFailures is how many tasks that cannot be deleted end a call:
	// where every one fails, it must not try them all.
	maxFinishedFailures = 100
	// minFinishedAge is how long a finished task stays whatever is asked: a
	// time given wrong, none or one to come, must never delete today's work.
	minFinishedAge = 24 * time.Hour
)

func checkFinishedBefore(before time.Time) error {
	if before.IsZero() || time.Since(before) < minFinishedAge {
		return fmt.Errorf("finished tasks are deleted only when untouched for %v or longer, not since %v", minFinishedAge, before)
	}
	return nil
}

// CountFinishedTasks counts what DeleteFinishedTasks would delete with no
// most, and deletes nothing.
func (c *controller) CountFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (int64, error) {
	if err := checkFinishedBefore(req.Before); err != nil {
		return 0, err
	}
	return c.repository.CountFinishedTasks(ctx, req.UserID, req.Before)
}

// DeleteFinishedTasks deletes up to req.Most of the account's tasks that are
// completed or rejected and untouched since req.Before, as DeleteTask deletes
// one, those of an archived workspace too. Each goes in a transaction of its
// own, so nobody waits for more than one. It answers how many it deleted; one
// it could not is passed over, and its error joined to the others', until there are too many.
func (c *controller) DeleteFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (int, error) {
	if err := checkFinishedBefore(req.Before); err != nil {
		return 0, err
	}
	deleted := 0
	var failed []error
	for after := int64(0); deleted < req.Most; {
		tasks, err := c.repository.ListFinishedTasks(ctx, req.UserID, req.Before, after, min(finishedTasksBatch, req.Most-deleted))
		if err != nil {
			return deleted, errors.Join(append(failed, err)...)
		}
		if len(tasks) == 0 {
			break
		}
		for _, t := range tasks {
			after = t.ID
			if err := ctx.Err(); err != nil {
				return deleted, errors.Join(append(failed, err)...)
			}
			err := c.deleteFinishedTask(ctx, req, t.WorkspaceID, t.ID)
			if errors.Is(err, base.ErrNotFound) {
				continue // touched since, or deleted by someone else
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("task %s: %w", monoflake.ID(t.ID), err))
				if len(failed) == maxFinishedFailures {
					return deleted, errors.Join(failed...)
				}
				continue
			}
			deleted++
		}
	}
	return deleted, errors.Join(failed...)
}

func (c *controller) deleteFinishedTask(ctx context.Context, req entity.FinishedTasksRequest, workspaceID, taskID int64) error {
	w, err := c.repository.GetWorkspace(ctx, workspaceID, req.UserID)
	if err != nil {
		return err
	}
	// No actor: the server's own, as its audit line says.
	if err := c.deleteTaskOf(ctx, w, taskID, req.UserID, 0, func() error {
		return c.repository.DeleteFinishedTask(ctx, workspaceID, taskID, req.UserID, req.Before)
	}); err != nil {
		return err
	}
	auditTask(ctx, audit.WorkspaceTaskExpire, monoflake.ID(req.UserID).String(), workspaceID, taskID).Msg("finished task expired")
	return nil
}
