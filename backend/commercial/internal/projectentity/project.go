// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectentity

import (
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// ProjectStatus is a project's status. 0 is unknown: a name the API does not
// know parses to it, and the controller refuses it. Appended, never
// renumbered.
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

// Active is whether the status counts toward a team's active projects:
// every one but archived, completed and rejected (and unknown).
func (s ProjectStatus) Active() bool {
	switch s {
	case ProjectStatusBacklog, ProjectStatusNotStarted, ProjectStatusOngoing, ProjectStatusBlocked:
		return true
	}
	return false
}

// ParseProjectStatus reads a status's name; unknown for any other.
func ParseProjectStatus(name string) ProjectStatus {
	switch name {
	case "backlog":
		return ProjectStatusBacklog
	case "notstarted":
		return ProjectStatusNotStarted
	case "ongoing":
		return ProjectStatusOngoing
	case "blocked":
		return ProjectStatusBlocked
	case "archived":
		return ProjectStatusArchived
	case "completed":
		return ProjectStatusCompleted
	case "rejected":
		return ProjectStatusRejected
	}
	return ProjectStatusUnknown
}

// IssuePriority is a project's or an issue's priority, from urgent to low, or none;
// none is the zero value. Appended, never renumbered.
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

// ParseIssuePriority reads a priority's name; false for any other.
func ParseIssuePriority(name string) (IssuePriority, bool) {
	switch name {
	case "none":
		return IssuePriorityNone, true
	case "urgent":
		return IssuePriorityUrgent, true
	case "high":
		return IssuePriorityHigh, true
	case "medium":
		return IssuePriorityMedium, true
	case "low":
		return IssuePriorityLow, true
	}
	return IssuePriorityNone, false
}

// LinkKind is what a link points at: the groups of a task's Links panel.
// Appended, never renumbered.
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

// ProjectColor is a project's colour, from a palette of its own (the Pano's
// green, amber and orange clash with status colours). Gray is the zero
// value. Appended, never renumbered.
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

// ParseProjectColor reads a colour's name; false for any other.
func ParseProjectColor(name string) (ProjectColor, bool) {
	switch name {
	case "gray":
		return ProjectColorGray, true
	case "blue":
		return ProjectColorBlue, true
	case "purple":
		return ProjectColorPurple, true
	case "pink":
		return ProjectColorPink, true
	case "red":
		return ProjectColorRed, true
	case "sky":
		return ProjectColorSky, true
	}
	return ProjectColorGray, false
}

// Day is a calendar day, "2027-01-15", never a moment in time; "" is none.
type Day = string

// Project is a team's project as its members see it. Description is empty
// in a search's rows.
type Project struct {
	ID                   int64
	TeamID               int64
	Name                 string
	Summary              string
	Description          string
	Icon                 string
	Color                ProjectColor
	Status               ProjectStatus
	Priority             IssuePriority
	Lead                 *entity.TeamOwner
	StartDate            Day
	TargetDate           Day
	SortOrder            float64
	CreatedBy            entity.TeamOwner
	CreatedByWorkspaceID int64
	Version              int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
	// Counts are its issues by status; Progress and Working what its row
	// shows of them.
	Counts   map[IssueStatus]int64
	Progress ProjectProgress
	Working  ProjectPeople
}

// ProjectMilestone is a step of a project.
type ProjectMilestone struct {
	ID          int64
	ProjectID   int64
	Name        string
	Description string
	TargetDate  Day
	SortOrder   float64
	Version     int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ProjectLink is a project's link: a Pano doc (DocID) or a URL.
type ProjectLink struct {
	ID            int64
	ProjectID     int64
	Kind          LinkKind
	Provider      LinkProvider
	URL           string
	DocID         int64
	Title         string
	AddedBy       entity.TeamOwner
	ByWorkspaceID int64
	CreatedAt     time.Time
}

// ProjectWorkspace is a workspace working on a project, with the team
// workspace it shows in and its owner.
type ProjectWorkspace struct {
	ProjectID       int64
	WorkspaceID     int64
	Name            string
	TeamWorkspaceID int64
	SharedName      string
	Owner           entity.TeamOwner
	CreatedAt       time.Time
}

// ProjectTeamCaps are the caps on a team's projects, and how many it has.
type ProjectTeamCaps struct {
	MaxProjects        int64
	MaxActiveProjects  int64
	ProjectCount       int64
	ActiveProjectCount int64
}

// ProjectCaps are the caps one project is held to; 0 is no cap.
type ProjectCaps struct {
	MaxMilestones    int64
	MaxLinks         int64
	MaxWorkspaces    int64
	MaxIssues        int64
	MaxLinksPerIssue int64
	// MaxBlockersPerIssue is how many issues one issue may wait on.
	MaxBlockersPerIssue int64
}

// ProjectDetail is a project with its milestones, links and workspaces, and
// the caps it is held to.
type ProjectDetail struct {
	Project    Project
	Milestones []ProjectMilestone
	Links      []ProjectLink
	Workspaces []ProjectWorkspace
	Caps       ProjectCaps
	// TeamVersion is the team's after a creation that set its issue key; 0
	// otherwise.
	TeamVersion int64
}

// SearchProjectsRequest searches a team's projects: Q in their names, any of
// Statuses (none: every one but archived), Limit of them after Cursor, a
// project id.
type SearchProjectsRequest struct {
	UserID   int64
	TeamID   int64
	Q        string
	Statuses []ProjectStatus
	Limit    int
	Cursor   int64
}

// ProjectPage is a page of a team's projects; NextCursor is 0 on the last.
type ProjectPage struct {
	Projects   []Project
	NextCursor int64
	Caps       ProjectTeamCaps
}

// ProjectFields are a project's settable fields. On an update a nil field is
// left as it is; on a create it takes its default.
type ProjectFields struct {
	Name        *string
	Summary     *string
	Description *string
	Icon        *string
	Color       *string
	Status      *string
	Priority    *string
	// LeadUserID 0 clears the lead.
	LeadUserID *int64
	StartDate  *Day
	TargetDate *Day
	SortOrder  *float64
}

// CreateProjectRequest creates a project. IssueKey sets the team's key in
// the same change when it has none, from TeamVersion. WorkspaceID, one of
// the caller's workspaces, is put on the new project in the same change.
type CreateProjectRequest struct {
	UserID      int64
	TeamID      int64
	Fields      ProjectFields
	IssueKey    string
	TeamVersion int64
	WorkspaceID int64
}

// WorkspaceProject is a project a workspace works on, in a team that may
// read the workspace's tasks, with the team's issue key; Milestones only
// when asked for.
type WorkspaceProject struct {
	Project    Project
	TeamKey    string
	Milestones []ProjectMilestone
}

// UpdateProjectRequest changes a project from Version.
type UpdateProjectRequest struct {
	UserID    int64
	TeamID    int64
	ProjectID int64
	Version   int64
	Fields    ProjectFields
}

// ProjectRef names a project, or one of its parts by ID, of a team, as the
// member UserID; Version is the one read, for a change.
type ProjectRef struct {
	UserID    int64
	TeamID    int64
	ProjectID int64
	ID        int64
	Version   int64
}

// MilestoneFields are a milestone's settable fields, as ProjectFields.
type MilestoneFields struct {
	Name        *string
	Description *string
	TargetDate  *Day
	SortOrder   *float64
}

// AddProjectLinkRequest links a Pano doc (DocID) or a URL to a project.
type AddProjectLinkRequest struct {
	Ref   ProjectRef
	URL   string
	DocID int64
	Title string
}
