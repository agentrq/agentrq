// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// TriggerTargets is an edition's target for an event trigger other than a
// workspace, such as a team's project: the trigger names it in place of a
// workspace.
type TriggerTargets interface {
	// Check checks a trigger that names no workspace, or names the other
	// target, before it is saved.
	Check(ctx context.Context, t model.EventTrigger) error
	// Err is the error to answer for a repository error of its save.
	Err(err error) error
}

// checkTriggerTarget checks what a trigger creates its work in: a workspace
// of the user's, or the edition's other target, never both. Without one, a
// trigger names a workspace.
func (c *controller) checkTriggerTarget(ctx context.Context, t model.EventTrigger) error {
	if c.triggers != nil && (t.ProjectID != 0 || t.WorkspaceID == 0) {
		return c.triggers.Check(ctx, t)
	}
	if t.WorkspaceID == 0 || t.ProjectID != 0 {
		return &entity.TeamError{Kind: entity.TeamInvalid, Message: "a trigger creates a task in a workspace: name it"}
	}
	ok, err := c.repository.CheckWorkspaceAccess(ctx, t.WorkspaceID, t.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("workspace not found")
	}
	return nil
}

// targetTrigger clears what only a task takes from a trigger into another
// target than a workspace: its assignee, schedule and command rule.
func targetTrigger(t model.EventTrigger) model.EventTrigger {
	if t.ProjectID != 0 {
		t.Assignee, t.CronSchedule, t.AllowAllCommands = "", "", false
	}
	return t
}

// fromTriggerSaveErr is the edition's answer to a repository error saving
// a trigger, the error as it came without one.
func (c *controller) fromTriggerSaveErr(err error) error {
	if c.triggers == nil {
		return err
	}
	return c.triggers.Err(err)
}

// listedTriggers are the triggers an edition can fire: without another
// target, those naming a workspace.
func (c *controller) listedTriggers(ts []model.EventTrigger) []model.EventTrigger {
	if c.triggers != nil {
		return ts
	}
	out := ts[:0:0]
	for _, t := range ts {
		if t.ProjectID == 0 {
			out = append(out, t)
		}
	}
	return out
}
