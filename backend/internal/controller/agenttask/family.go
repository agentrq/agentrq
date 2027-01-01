// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// GetFamilyTask is a task, with its thread, of any workspace in this one's
// fork family, a parent and its forks, and that workspace's name. It is for
// reading only: GetTask and task stay with this workspace, as every write and
// permission check goes by them.
func (c Controller) GetFamilyTask(ctx context.Context, taskID int64) (entity.Task, string, error) {
	row, err := c.Repo.SystemGetTask(ctx, taskID)
	if err != nil {
		return entity.Task{}, "", err
	}
	if row.UserID != c.uid() {
		return entity.Task{}, "", base.ErrNotFound
	}
	own := c.started
	if own.ID == 0 { // it could not be read when the server started
		if own, err = c.Repo.SystemGetWorkspace(ctx, c.workspaceID); err != nil {
			return entity.Task{}, "", err
		}
	}
	w, err := c.Repo.SystemGetWorkspace(ctx, row.WorkspaceID)
	if err != nil {
		return entity.Task{}, "", err
	}
	if w.UserID != c.uid() || w.ContentID() != own.ContentID() {
		return entity.Task{}, "", base.ErrNotFound
	}
	m, err := c.Repo.GetTask(ctx, w.ID, taskID, c.uid())
	if err != nil {
		return entity.Task{}, "", err
	}
	return modelMapper.FromTaskModelToTaskEntity(m), w.Name, nil
}
