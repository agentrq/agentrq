// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// ProjectStatus is a project's status, stored as its number. Values are
// appended, never renumbered: the number is stored on every project.
type ProjectStatus uint8

const (
	ProjectStatusUnknown ProjectStatus = iota
	ProjectStatusBacklog
	ProjectStatusNotStarted
	ProjectStatusOngoing
	ProjectStatusBlocked
	ProjectStatusArchived
	ProjectStatusCompleted
	ProjectStatusRejected
)

func (s ProjectStatus) String() string {
	switch s {
	case ProjectStatusBacklog:
		return "backlog"
	case ProjectStatusNotStarted:
		return "notstarted"
	case ProjectStatusOngoing:
		return "ongoing"
	case ProjectStatusBlocked:
		return "blocked"
	case ProjectStatusArchived:
		return "archived"
	case ProjectStatusCompleted:
		return "completed"
	case ProjectStatusRejected:
		return "rejected"
	}
	return "unknown"
}

// ActiveProjectStatuses are the statuses a team's active-project cap
// counts: every one but archived, completed and rejected.
var ActiveProjectStatuses = []ProjectStatus{ProjectStatusBacklog, ProjectStatusNotStarted, ProjectStatusOngoing, ProjectStatusBlocked}

// IssuePriority is a project's or an issue's priority, on Linear's scale.
// Appended, never renumbered.
type IssuePriority uint8

const (
	IssuePriorityNone IssuePriority = iota
	IssuePriorityUrgent
	IssuePriorityHigh
	IssuePriorityMedium
	IssuePriorityLow
)

func (p IssuePriority) String() string {
	switch p {
	case IssuePriorityUrgent:
		return "urgent"
	case IssuePriorityHigh:
		return "high"
	case IssuePriorityMedium:
		return "medium"
	case IssuePriorityLow:
		return "low"
	}
	return "none"
}

// LinkKind is what a project's or an issue's link points at: the groups of
// a task's Links panel. Appended, never renumbered.
type LinkKind uint8

const (
	LinkKindUnknown LinkKind = iota
	LinkKindTask
	LinkKindPullRequest
	LinkKindIssue
	LinkKindRun
	LinkKindPano
	LinkKindExternal
)

func (k LinkKind) String() string {
	switch k {
	case LinkKindTask:
		return "task"
	case LinkKindPullRequest:
		return "pullRequest"
	case LinkKindIssue:
		return "issue"
	case LinkKindRun:
		return "run"
	case LinkKindPano:
		return "pano"
	case LinkKindExternal:
		return "external"
	}
	return "unknown"
}

// LinkProvider is where a link points. Appended, never renumbered.
type LinkProvider uint8

const (
	LinkProviderUnknown LinkProvider = iota
	LinkProviderAgentRQ
	LinkProviderGitHub
	LinkProviderGitLab
	LinkProviderOther
)

func (p LinkProvider) String() string {
	switch p {
	case LinkProviderAgentRQ:
		return "agentrq"
	case LinkProviderGitHub:
		return "github"
	case LinkProviderGitLab:
		return "gitlab"
	case LinkProviderOther:
		return "other"
	}
	return "unknown"
}

// ProjectColor is a project's colour, its own palette rather than the
// Pano's. Gray is the zero value, so a project named with none is gray.
// Appended, never renumbered.
type ProjectColor uint8

const (
	ProjectColorGray ProjectColor = iota
	ProjectColorBlue
	ProjectColorPurple
	ProjectColorPink
	ProjectColorRed
	ProjectColorSky
)

func (c ProjectColor) String() string {
	switch c {
	case ProjectColorBlue:
		return "blue"
	case ProjectColorPurple:
		return "purple"
	case ProjectColorPink:
		return "pink"
	case ProjectColorRed:
		return "red"
	case ProjectColorSky:
		return "sky"
	}
	return "gray"
}

// Project is a team's piece of work, with milestones, links and the
// workspaces working on it. NameKey is the name lowercased in Go (SQLite's
// LOWER folds ASCII only), for search. StartDate and TargetDate are calendar
// days, stored at midnight UTC. Version counts its writes: a change names the
// version it read and is refused if another landed first.
type Project struct {
	ID          int64         `gorm:"primaryKey;autoIncrement:false"`
	TeamID      int64         `gorm:"not null;index:idx_projects_team_id_sort_order,priority:1"`
	Name        string        `gorm:"type:varchar(128);not null"`
	NameKey     string        `gorm:"type:varchar(128);not null"`
	Summary     string        `gorm:"type:varchar(255);not null;default:''"`
	Description string        `gorm:"type:text"`
	Icon        string        `gorm:"type:varchar(32);not null;default:''"`
	Color       ProjectColor  `gorm:"type:smallint;not null;default:0"`
	Status      ProjectStatus `gorm:"type:smallint;not null;default:0"`
	Priority    IssuePriority `gorm:"type:smallint;not null;default:0"`
	// LeadUserID is a member, 0 for none; cleared when they leave the team.
	LeadUserID int64      `gorm:"not null;default:0"`
	StartDate  *time.Time `gorm:"type:date"`
	TargetDate *time.Time `gorm:"type:date"`
	SortOrder  float64    `gorm:"not null;default:0;index:idx_projects_team_id_sort_order,priority:2"`
	// CreatedByUserID is the member who created it; CreatedByWorkspaceID the
	// workspace whose agent did (its parent, for a fork), 0 for a person.
	CreatedByUserID      int64 `gorm:"not null;default:0"`
	CreatedByWorkspaceID int64 `gorm:"not null;default:0"`
	Version              int64 `gorm:"not null;default:1"`
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// ProjectMilestone is a step of a project, such as "Beta". TeamID is the
// project's, for the membership check on one row and the team's delete.
type ProjectMilestone struct {
	ID          int64      `gorm:"primaryKey;autoIncrement:false"`
	TeamID      int64      `gorm:"not null;index:idx_project_milestones_team_id"`
	ProjectID   int64      `gorm:"not null;index:idx_project_milestones_project_id_sort_order,priority:1"`
	Name        string     `gorm:"type:varchar(128);not null"`
	Description string     `gorm:"type:text"`
	TargetDate  *time.Time `gorm:"type:date"`
	SortOrder   float64    `gorm:"not null;default:0;index:idx_project_milestones_project_id_sort_order,priority:2"`
	Version     int64      `gorm:"not null;default:1"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ProjectLink is a project's link to a Pano doc (TargetID, URL empty) or to
// a URL, http or https only. KeyHash is xxhash of the link's identity, the
// key the Links panel dedupes on (`owner/repo#12`, a doc's id, the URL), so
// `/pull/12` and `/pull/12/files` are one link.
type ProjectLink struct {
	ID        int64        `gorm:"primaryKey;autoIncrement:false"`
	TeamID    int64        `gorm:"not null;index:idx_project_links_team_id"`
	ProjectID int64        `gorm:"not null;uniqueIndex:uk_project_links_project_id_key_hash,priority:1"`
	Kind      LinkKind     `gorm:"type:smallint;not null;default:0"`
	Provider  LinkProvider `gorm:"type:smallint;not null;default:0"`
	URL       string       `gorm:"type:varchar(2048);not null;default:''"`
	TargetID  int64        `gorm:"not null;default:0;index:idx_project_links_target_id,where:target_id <> 0"`
	KeyHash   int64        `gorm:"not null;uniqueIndex:uk_project_links_project_id_key_hash,priority:2"`
	Title     string       `gorm:"type:varchar(255);not null;default:''"`
	// UserID is the member who added it; ByWorkspaceID the workspace whose
	// agent did, 0 for a person.
	UserID        int64   `gorm:"not null;default:0"`
	ByWorkspaceID int64   `gorm:"not null;default:0"`
	SortOrder     float64 `gorm:"not null;default:0"`
	CreatedAt     time.Time
}

// ProjectWorkspace is a workspace working on a project: one its owner,
// UserID, shared with the project's team with its tasks visible. A fork
// follows its parent, which is the one named here. The row goes in the same
// transaction as that share's end.
type ProjectWorkspace struct {
	ID          int64 `gorm:"primaryKey;autoIncrement:false"`
	TeamID      int64 `gorm:"not null;index:idx_project_workspaces_team_id_user_id,priority:1"`
	ProjectID   int64 `gorm:"not null;uniqueIndex:uk_project_workspaces_project_id_workspace_id,priority:1"`
	WorkspaceID int64 `gorm:"not null;uniqueIndex:uk_project_workspaces_project_id_workspace_id,priority:2;index:idx_project_workspaces_workspace_id"`
	UserID      int64 `gorm:"not null;index:idx_project_workspaces_team_id_user_id,priority:2"`
	CreatedAt   time.Time
}

// What a team management activity records for a team's issue key.
const TeamActivityIssueKeySet = "team.issueKeySet"
