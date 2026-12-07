// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// checkTriggerTarget checks what a trigger creates its work in: a workspace
// of the user's, or a team's project, never both. One into a project emits
// no event on completion, since events belong to one account and the member
// who picks the issue up may be someone else. Whether the user is in the
// project's team, and it is not archived, the repository checks as it saves.
func (c *controller) checkTriggerTarget(ctx context.Context, uid, workspaceID, projectID, emitEventID int64) error {
	if (workspaceID == 0) == (projectID == 0) {
		return &entity.TeamError{Kind: entity.TeamInvalid, Message: "a trigger creates a task in a workspace or an issue in a project: name one of them"}
	}
	if projectID != 0 {
		if !c.projectsEnabled {
			return &entity.TeamError{Kind: entity.TeamForbidden, Message: "projects are turned off on this server"}
		}
		if emitEventID != 0 {
			return &entity.TeamError{Kind: entity.TeamInvalid, Message: "a trigger into a project emits no event on completion"}
		}
		return nil
	}
	ok, err := c.repository.CheckWorkspaceAccess(ctx, workspaceID, uid)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("workspace not found")
	}
	return nil
}

// projectTrigger clears what only a task takes from a trigger into a
// project: its assignee, schedule and command rule.
func projectTrigger(t model.EventTrigger) model.EventTrigger {
	if t.ProjectID != 0 {
		t.Assignee, t.CronSchedule, t.AllowAllCommands = "", "", false
	}
	return t
}

// fromTriggerProjectErr names an archived project; a project the user cannot
// see is ErrNotFound as it came.
func fromTriggerProjectErr(err error) error {
	if errors.Is(err, base.ErrProjectArchived) {
		return &entity.TeamError{Kind: entity.TeamConflict, Message: "the project is archived: unarchive it first"}
	}
	return err
}
