// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package projectrepo stores teams' projects and issues. It shares core's
// database and the few helpers base exports, and adds to core's own changes
// through base.Hooks (hooks.go), in their transactions.
package projectrepo

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// Repository is the projects' and issues' store.
type Repository interface {
	CreateProject(ctx context.Context, p projectmodel.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64) (ProjectRow, int64, error)
	CreateProjectWithWorkspace(ctx context.Context, p projectmodel.Project, issueKey string, teamVersion int64, keyAct model.TeamManagementActivity, maxProjects, maxActive int64, pw projectmodel.ProjectWorkspace, maxWorkspaces int64) (ProjectRow, int64, error)
	GetProject(ctx context.Context, userID, teamID, projectID int64) (ProjectRow, error)
	SearchProjects(ctx context.Context, f ProjectFilter) ([]ProjectRow, error)
	CountTeamProjects(ctx context.Context, teamID int64) (int64, int64, error)
	UpdateProject(ctx context.Context, ch ProjectChange, columns map[string]any, maxActive int64) (ProjectRow, error)
	DeleteProject(ctx context.Context, ch ProjectChange) error
	CreateProjectMilestone(ctx context.Context, m projectmodel.ProjectMilestone, userID, max int64) (projectmodel.ProjectMilestone, error)
	ListProjectMilestones(ctx context.Context, projectID int64) ([]projectmodel.ProjectMilestone, error)
	UpdateProjectMilestone(ctx context.Context, ch ProjectChange, columns map[string]any) (projectmodel.ProjectMilestone, error)
	DeleteProjectMilestone(ctx context.Context, ch ProjectChange) error
	AddProjectLink(ctx context.Context, l projectmodel.ProjectLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (ProjectLinkRow, bool, error)
	ListProjectLinks(ctx context.Context, projectID int64, now time.Time) ([]ProjectLinkRow, error)
	RemoveProjectLink(ctx context.Context, ch ProjectChange) error
	AddProjectWorkspace(ctx context.Context, pw projectmodel.ProjectWorkspace, max int64) (ProjectWorkspaceRow, error)
	ListProjectWorkspaces(ctx context.Context, projectID int64) ([]ProjectWorkspaceRow, error)
	ListWorkspaceProjects(ctx context.Context, workspaceID, userID int64) ([]WorkspaceProjectRow, error)
	RemoveProjectWorkspace(ctx context.Context, ch ProjectChange) error
	ProjectIssueCounts(ctx context.Context, projectIDs []int64) ([]ProjectIssueCount, error)
	ProjectWorkers(ctx context.Context, projectIDs []int64) ([]ProjectWorkerRow, error)
	CreateIssue(ctx context.Context, iss projectmodel.Issue, maxIssues int64) (IssueRow, error)
	GetIssue(ctx context.Context, userID, teamID, issueID int64) (IssueRow, error)
	GetIssueByNumber(ctx context.Context, userID, teamID, number int64) (IssueRow, error)
	SearchIssues(ctx context.Context, f IssueFilter) ([]IssueRow, error)
	CountSubIssues(ctx context.Context, parentIDs []int64) ([]SubIssueCount, error)
	ListIssueTasks(ctx context.Context, issueID int64) ([]IssueTaskRow, error)
	ListIssueActivities(ctx context.Context, issueID int64, limit int, after int64) ([]IssueActivityRow, error)
	UpdateIssue(ctx context.Context, ch IssueChange, u IssueUpdate, maxIssues int64) (IssueRow, error)
	DeleteIssue(ctx context.Context, ch IssueChange) error
	CreateIssueTask(ctx context.Context, t model.Task, w IssueWork) (IssueWorkResult, error)
	UnlinkIssueTask(ctx context.Context, ch IssueChange, taskID int64) error
	ListIssueTeams(ctx context.Context, issueIDs []int64) ([]projectmodel.Issue, error)
	ListIssueLinks(ctx context.Context, issueID int64, now time.Time) ([]IssueLinkRow, error)
	CopyIssueLinks(ctx context.Context, c IssueLinkCopy) (int64, int, error)
	AddIssueLink(ctx context.Context, l projectmodel.IssueLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (IssueLinkRow, bool, error)
	RemoveIssueLink(ctx context.Context, ch IssueChange, linkID int64) error
	AddIssueBlocker(ctx context.Context, ch IssueChange, blockerID, max int64) error
	RemoveIssueBlocker(ctx context.Context, ch IssueChange, blockerID int64) error
	ListIssueBlockers(ctx context.Context, issueID int64) (blockedBy, blocks []IssueBlockerRow, err error)
	CountOpenBlockers(ctx context.Context, issueIDs []int64) ([]OpenBlockerCount, error)
	// CreateTriggeredIssue creates an event trigger's issue in its project's
	// team, as CreateIssue does.
	CreateTriggeredIssue(ctx context.Context, iss projectmodel.Issue, maxIssues int64) (IssueRow, error)
	// ListEventIssues is the issues an event's triggers created, in the
	// teams userID is in.
	ListEventIssues(ctx context.Context, userID, eventID int64) ([]IssueRow, error)
}

type repository struct {
	db dbconn.DBConn
}

// New is the store over core's database.
func New(db dbconn.DBConn) Repository {
	return &repository{db: db}
}

func (r *repository) conn(ctx context.Context) *gorm.DB {
	return r.db.Conn(ctx).WithContext(ctx)
}
