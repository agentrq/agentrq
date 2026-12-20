// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// TaskPlanUpdatedEvent carries a task's plan, written, replaced or withdrawn.
const TaskPlanUpdatedEvent = "taskPlan.updated"

// Plans keeps the plans the workspace's agent works to, one per task.
type Plans struct{ c Controller }

// Plans is the workspace's task plans.
func (c Controller) Plans() Plans { return Plans{c: c} }

// Save writes or replaces the plan of a task of this workspace, in one statement.
func (s Plans) Save(ctx context.Context, taskID int64, content string) error {
	p, err := s.c.Repo.SaveTaskPlan(ctx, model.TaskPlan{ID: taskID, UpdatedAt: time.Now().UTC(), Content: content}, s.c.workspaceID, s.c.uid())
	if errors.Is(err, base.ErrNotFound) {
		return fmt.Errorf("task %s is not in this workspace", monoflake.ID(taskID).String())
	}
	if err != nil {
		return err
	}
	s.c.audited(ctx, audit.PlanSave, taskID).Msg("plan saved")
	s.publish(taskID, &p)
	return nil
}

// Delete removes the plan of a task of this workspace.
func (s Plans) Delete(ctx context.Context, taskID int64) error {
	if err := s.c.Repo.DeleteTaskPlan(ctx, taskID, s.c.workspaceID, s.c.uid()); err != nil {
		return err
	}
	s.c.audited(ctx, audit.PlanDelete, taskID).Msg("plan deleted")
	s.publish(taskID, nil)
	return nil
}

// publish puts the plan on the stream, or its withdrawal when p is nil.
func (s Plans) publish(taskID int64, p *model.TaskPlan) {
	s.c.Bus.Publish(s.c.workspaceID, s.c.owner, eventbus.Event{
		Type:    TaskPlanUpdatedEvent,
		Payload: mapper.FromTaskPlanEntityToUpdatedView(s.c.workspaceID, taskID, modelMapper.FromTaskPlanModelToTaskPlanEntity(p)),
	})
}
