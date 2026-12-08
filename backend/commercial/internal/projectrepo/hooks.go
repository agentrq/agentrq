// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Hooks are what projects and issues add to core's own changes, in their
// transactions: an issue follows its tasks, and a task, workspace, member,
// share or doc that goes takes its part of the projects with it.
func Hooks() base.Hooks {
	return base.Hooks{
		TaskChanged: followTaskChange,
		TaskMoved:   leaveIssueOnMove,
		TaskDeleting: func(tx *gorm.DB, tasks *gorm.DB, userID int64, at time.Time) error {
			// Off its issue first, the task's row before the issue's, so the
			// issue is worked out from the tasks left.
			_, err := unlinkTasks(tx, tasks, issueActor{UserID: userID, At: at})
			return err
		},
		TasksDeleted: deleteTaskLinks,
		WorkspaceArchived: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			// Teammates can no longer read it, so it leaves the projects,
			// and its tasks and its forks' their issues.
			if err := unlinkWorkspaceTasks(tx, workspaceID, 0, issueActor{UserID: userID, At: at}); err != nil {
				return err
			}
			return deleteWorkspaceProjects(tx, workspaceID)
		},
		WorkspaceDeleting: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			// Its tasks and its forks' leave the issues they work on, which
			// are worked out again: a fork works for its parent on a project.
			return unlinkWorkspaceTasks(tx, workspaceID, 0, issueActor{UserID: userID, At: at})
		},
		// After the workspace's row, whose lock a project's add waits on: one
		// added before that is deleted here, and none can be after.
		WorkspaceDeleted:  deleteWorkspaceProjects,
		WorkspaceIDReset:  resetWorkspaceID,
		WorkspaceIDTables: []any{&projectmodel.ProjectWorkspace{}},
		TeamDeleting:      deleteTeamProjects,
		MemberLeaving:     dropMemberProjects,
		WorkspaceUnshared: dropWorkspaceProjects,
		PanoDocUnshared:   dropPanoDocLinks,
		SaveTrigger:       saveProjectTrigger,
		OrphanedTriggers:  deleteOrphanedProjectTriggers,
	}
}

// deleteTaskLinks deletes issues' links naming the tasks: links to tasks
// that are gone.
func deleteTaskLinks(tx *gorm.DB, taskIDs any) error {
	return tx.Where("target_id <> 0 AND kind = ? AND target_id IN (?)", projectmodel.LinkKindTask, taskIDs).Delete(&projectmodel.IssueLink{}).Error
}

// deleteWorkspaceProjects takes the workspace off every project.
func deleteWorkspaceProjects(tx *gorm.DB, workspaceID int64) error {
	return tx.Where("workspace_id = ?", workspaceID).Delete(&projectmodel.ProjectWorkspace{}).Error
}

// resetWorkspaceID moves what the workspace's agent created, and the
// changes it made, in any team, to its new id.
func resetWorkspaceID(tx *gorm.DB, userID, oldID, newID int64) error {
	for _, update := range []func() *gorm.DB{
		// The projects its agent created, and the links it added.
		func() *gorm.DB {
			return tx.Model(&projectmodel.Project{}).Where("created_by_user_id = ? AND created_by_workspace_id = ?", userID, oldID).UpdateColumn("created_by_workspace_id", newID)
		},
		func() *gorm.DB {
			return tx.Model(&projectmodel.ProjectLink{}).Where("user_id = ? AND by_workspace_id = ?", userID, oldID).UpdateColumn("by_workspace_id", newID)
		},
		// The issues its agent created, and the changes it made to any.
		func() *gorm.DB {
			return tx.Model(&projectmodel.Issue{}).Where("creator_user_id = ? AND created_by_workspace_id = ?", userID, oldID).UpdateColumn("created_by_workspace_id", newID)
		},
		func() *gorm.DB {
			return tx.Model(&projectmodel.IssueActivity{}).Where("actor_user_id = ? AND by_workspace_id = ?", userID, oldID).UpdateColumn("by_workspace_id", newID)
		},
		func() *gorm.DB {
			return tx.Model(&projectmodel.IssueLink{}).Where("added_by_user_id = ? AND by_workspace_id = ?", userID, oldID).UpdateColumn("by_workspace_id", newID)
		},
		func() *gorm.DB {
			return tx.Model(&projectmodel.IssueBlocker{}).Where("created_by_user_id = ? AND created_by_workspace_id = ?", userID, oldID).UpdateColumn("created_by_workspace_id", newID)
		},
	} {
		if err := update().Error; err != nil {
			return err
		}
	}
	return nil
}
