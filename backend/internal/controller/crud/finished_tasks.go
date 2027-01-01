// Copyright 2027 Contextual, Inc. https://agentrq.com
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
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

const (
	// finishedTasksBatch is how many finished tasks one query lists.
	finishedTasksBatch = 100
	// docsLooks is how often one task's deletion looks at the docs again, when
	// one is saved in between, before it leaves the task to the next clean-up.
	docsLooks = 5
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

// CountFinishedTasks counts what DeleteFinishedTasks would delete, called
// to the end, and deletes nothing.
func (c *controller) CountFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (int64, error) {
	if err := checkFinishedBefore(req.Before); err != nil {
		return 0, err
	}
	shown, err := c.tasksShown(ctx, req.UserID)
	if err != nil {
		return 0, err
	}
	return c.repository.CountFinishedTasks(ctx, req.UserID, req.Before, shown)
}

// DeleteFinishedTasks deletes the account's tasks that are completed or
// rejected and untouched since req.Before, as DeleteTask deletes one, those of
// an archived workspace too. Each goes in a transaction of its own, so nobody
// waits for more than one. One a doc links to, or shows a file of by its
// address, stays, as the doc would lose it. It tries up to req.Most, by id from
// after req.After on; one it cannot delete is passed over, and its error joined
// to the others'.
func (c *controller) DeleteFinishedTasks(ctx context.Context, req entity.FinishedTasksRequest) (entity.FinishedTasksResponse, error) {
	rs := entity.FinishedTasksResponse{Last: req.After}
	if err := checkFinishedBefore(req.Before); err != nil {
		return rs, err
	}
	// None tried would answer as none left.
	if req.Most <= 0 {
		return rs, fmt.Errorf("finished tasks are tried some at a time, not %d", req.Most)
	}
	var failed []error
	for left := req.Most; left > 0; {
		tasks, err := c.repository.ListFinishedTasks(ctx, req.UserID, req.Before, rs.Last, min(finishedTasksBatch, left))
		if err != nil {
			return rs, errors.Join(append(failed, err)...)
		}
		if len(tasks) == 0 {
			rs.Last = 0
			break
		}
		left -= len(tasks)
		for _, t := range tasks {
			if err := ctx.Err(); err != nil {
				return rs, errors.Join(append(failed, err)...)
			}
			var shown bool
			err := error(base.ErrDocsChanged)
			for looks := 0; looks < docsLooks && errors.Is(err, base.ErrDocsChanged); looks++ {
				// Asked for each: a doc may have been saved since the last one.
				var docs entity.DocsStamp
				if shown, docs, err = c.showsFileOf(ctx, req.UserID, t.ID); err != nil {
					return rs, errors.Join(append(failed, err)...)
				}
				if !shown {
					err = c.deleteFinishedTask(ctx, req, t.WorkspaceID, t.ID, docs)
				}
			}
			rs.Last = t.ID
			// The others were touched since, or deleted by someone else.
			if shown || errors.Is(err, base.ErrNotFound) || errors.Is(err, base.ErrDocsChanged) {
				continue
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("task %s: %w", monoflake.ID(t.ID), err))
				continue
			}
			rs.Deleted++
		}
	}
	return rs, errors.Join(failed...)
}

func (c *controller) deleteFinishedTask(ctx context.Context, req entity.FinishedTasksRequest, workspaceID, taskID int64, docs entity.DocsStamp) error {
	w, err := c.repository.GetWorkspace(ctx, workspaceID, req.UserID)
	if err != nil {
		return err
	}
	// No actor: the server's own, as its audit line says.
	if err := c.deleteTaskOf(ctx, w, taskID, req.UserID, 0, func() ([]entity.TaskFile, error) {
		files, err := c.repository.DeleteFinishedTask(ctx, workspaceID, taskID, req.UserID, req.Before, modelMapper.FromDocsStampEntityToModel(docs))
		return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
	}); err != nil {
		return err
	}
	auditTask(ctx, audit.WorkspaceTaskExpire, monoflake.ID(req.UserID).String(), workspaceID, taskID).Msg("finished task expired")
	return nil
}
