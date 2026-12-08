// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Event triggers into a team's project: when the event fires, the consumer
// creates an issue in the project, as the trigger's owner. The rules
// (docs/agents/events.md, docs/agents/projects.md):
//
//   - A trigger into a project rests on the project and on its owner being in
//     the project's team. Saving one takes the team's row, then the
//     project's, so a leave, a team delete or a project delete running at the
//     same time either waits or makes the save fail; each of those deletes
//     the triggers after the row the save waits on.
//   - Archiving keeps them, as it keeps the project's other parts; the
//     consumer skips an archived project.

// saveProjectTrigger writes a trigger into a project with write (Create or
// Save), only while its owner is in the project's team and the project is
// not archived, checked under the team's and the project's locks:
// ErrNotFound or ErrProjectArchived otherwise.
func saveProjectTrigger(db *gorm.DB, t model.EventTrigger, write func(*gorm.DB, any) *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		p, err := base.First[projectmodel.Project](tx.Select("id, team_id").Where("id = ?", t.ProjectID))
		if err != nil {
			return err
		}
		if err := base.LockTeam(tx, p.TeamID); err != nil {
			return err
		}
		if _, err := base.TeamMember(tx, p.TeamID, t.UserID); err != nil {
			return err
		}
		if err := lockOpenProject(tx, p.TeamID, p.ID, 0, 0); err != nil {
			return err
		}
		return write(tx, &t).Error
	})
}

// deleteOrphanedProjectTriggers deletes the triggers into a project that is
// gone, or whose team their owner is no longer in.
func deleteOrphanedProjectTriggers(tx *gorm.DB) *gorm.DB {
	return tx.Where("project_id <> 0 AND NOT EXISTS (SELECT 1 FROM projects " +
		"JOIN team_members ON team_members.team_id = projects.team_id AND team_members.user_id = event_triggers.user_id " +
		"WHERE projects.id = event_triggers.project_id)").Delete(&model.EventTrigger{})
}

// deleteProjectTriggers deletes the triggers into a project, as it goes.
func deleteProjectTriggers(tx *gorm.DB, projectID int64) error {
	return tx.Where("project_id <> 0 AND project_id = ?", projectID).Delete(&model.EventTrigger{}).Error
}

// deleteTeamProjectTriggers deletes the triggers into a team's projects:
// every member's when userID is 0 (the team goes), else that member's (they
// leave or are removed).
func deleteTeamProjectTriggers(tx *gorm.DB, teamID, userID int64) error {
	q := tx.Where("project_id <> 0 AND project_id IN (?)", tx.Model(&projectmodel.Project{}).Select("id").Where("team_id = ?", teamID))
	if userID != 0 {
		q = q.Where("user_id = ?", userID)
	}
	return q.Delete(&model.EventTrigger{}).Error
}

// CreateTriggeredIssue creates an issue as CreateIssue does, in the team
// whose project iss.ProjectID is: ErrNotFound when there is no such project
// or its creator is not in the team, ErrProjectArchived when it is archived.
func (r *repository) CreateTriggeredIssue(ctx context.Context, iss projectmodel.Issue, maxIssues int64) (IssueRow, error) {
	p, err := base.First[projectmodel.Project](r.conn(ctx).Select("id, team_id").Where("id = ?", iss.ProjectID))
	if err != nil {
		return IssueRow{}, err
	}
	iss.TeamID = p.TeamID
	return r.CreateIssue(ctx, iss, maxIssues)
}

// ListEventIssues is the issues an event's triggers created, newest first,
// in the teams userID is in.
func (r *repository) ListEventIssues(ctx context.Context, userID, eventID int64) ([]IssueRow, error) {
	rows := []IssueRow{}
	err := issueRows(r.conn(ctx)).
		Joins("JOIN team_members ON team_members.team_id = issues.team_id AND team_members.user_id = ?", userID).
		Where("issues.trigger_id <> 0 AND issues.trigger_id = ?", eventID).
		Order("issues.created_at DESC, issues.id DESC").Find(&rows).Error
	return rows, err
}
