// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectview

import (
	"time"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// Project is a team's project. Dates are calendar days ("2027-01-15", ""
// for none). counts are its issues by status, empty until issues exist.
// description is left out of a search's rows.
type Project struct {
	ID                   string           `json:"id"`
	TeamID               string           `json:"teamId"`
	Name                 string           `json:"name"`
	Summary              string           `json:"summary"`
	Description          string           `json:"description,omitempty"`
	Icon                 string           `json:"icon"`
	Color                string           `json:"color"`
	Status               string           `json:"status"`
	Priority             string           `json:"priority"`
	Lead                 *view.TeamOwner  `json:"lead"`
	StartDate            string           `json:"startDate"`
	TargetDate           string           `json:"targetDate"`
	SortOrder            float64          `json:"sortOrder"`
	CreatedBy            view.TeamOwner   `json:"createdBy"`
	CreatedByWorkspaceID string           `json:"createdByWorkspaceId,omitempty"`
	Version              int64            `json:"version"`
	Counts               map[string]int64 `json:"counts"`
	Progress             ProjectProgress  `json:"progress"`
	Working              ProjectPeople    `json:"working"`
	CreatedAt            time.Time        `json:"createdAt"`
	UpdatedAt            time.Time        `json:"updatedAt"`
}

// ProjectProgress is how far a project's issues are: completed out of all
// but rejected (total), and how many are rejected.
type ProjectProgress struct {
	Completed int64 `json:"completed"`
	Total     int64 `json:"total"`
	Rejected  int64 `json:"rejected"`
}

// ProjectPeople are the members working on a project now, up to three of
// them, the latest active first, and how many there are.
type ProjectPeople struct {
	People []view.TeamOwner `json:"people"`
	Total  int64            `json:"total"`
}

// ProjectMilestone is a step of a project.
type ProjectMilestone struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"projectId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	TargetDate  string    `json:"targetDate"`
	SortOrder   float64   `json:"sortOrder"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// ProjectLink is a project's link: a Pano doc (docId, its title now) or a
// URL. kind is task, pullRequest, issue, run, pano or external; provider
// agentrq, github, gitlab or other.
type ProjectLink struct {
	ID            string         `json:"id"`
	ProjectID     string         `json:"projectId"`
	Kind          string         `json:"kind"`
	Provider      string         `json:"provider"`
	URL           string         `json:"url,omitempty"`
	DocID         string         `json:"docId,omitempty"`
	Title         string         `json:"title"`
	AddedBy       view.TeamOwner `json:"addedBy"`
	ByWorkspaceID string         `json:"byWorkspaceId,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}

// ProjectWorkspace is a workspace working on a project: its name, the team
// workspace it shows in, and its owner, who alone takes it off.
type ProjectWorkspace struct {
	ProjectID       string         `json:"projectId"`
	WorkspaceID     string         `json:"workspaceId"`
	Name            string         `json:"name"`
	TeamWorkspaceID string         `json:"teamWorkspaceId"`
	SharedName      string         `json:"sharedName"`
	Owner           view.TeamOwner `json:"owner"`
	CreatedAt       time.Time      `json:"createdAt"`
}

// ProjectTeamCaps are the caps on a team's projects, and its counts.
// maxActiveProjects 0 is no separate cap.
type ProjectTeamCaps struct {
	MaxProjects        int64 `json:"maxProjects"`
	MaxActiveProjects  int64 `json:"maxActiveProjects"`
	ProjectCount       int64 `json:"projectCount"`
	ActiveProjectCount int64 `json:"activeProjectCount"`
}

// ProjectCaps are the caps a project is held to; 0 is no cap.
type ProjectCaps struct {
	MaxMilestones    int64 `json:"maxMilestones"`
	MaxLinks         int64 `json:"maxLinks"`
	MaxWorkspaces    int64 `json:"maxWorkspaces"`
	MaxIssues        int64 `json:"maxIssues"`
	MaxLinksPerIssue int64 `json:"maxLinksPerIssue"`
	// MaxBlockersPerIssue is how many issues one issue may wait on; 0 is no
	// cap.
	MaxBlockersPerIssue int64 `json:"maxBlockersPerIssue"`
}

// SearchProjectsResponse is a page of a team's projects; nextCursor is ""
// on the last page.
type SearchProjectsResponse struct {
	Projects   []Project       `json:"projects"`
	NextCursor string          `json:"nextCursor"`
	Caps       ProjectTeamCaps `json:"caps"`
}

// ProjectResponse is a project with its milestones, links, workspaces and
// caps. teamVersion is the team's after a creation that set its issue key.
type ProjectResponse struct {
	Project     Project            `json:"project"`
	Milestones  []ProjectMilestone `json:"milestones"`
	Links       []ProjectLink      `json:"links"`
	Workspaces  []ProjectWorkspace `json:"workspaces"`
	Caps        ProjectCaps        `json:"caps"`
	TeamVersion int64              `json:"teamVersion,omitempty"`
}

// ProjectRequest creates a project, or changes one from version. A field
// left out is left as it is (on a create, its default); leadUserId "" clears
// the lead, a date "" clears it. A create may set the team's issueKey when
// it has none, sending the team's teamVersion.
type ProjectRequest struct {
	Version     int64    `json:"version"`
	Name        *string  `json:"name"`
	Summary     *string  `json:"summary"`
	Description *string  `json:"description"`
	Icon        *string  `json:"icon"`
	Color       *string  `json:"color"`
	Status      *string  `json:"status"`
	Priority    *string  `json:"priority"`
	LeadUserID  *string  `json:"leadUserId"`
	StartDate   *string  `json:"startDate"`
	TargetDate  *string  `json:"targetDate"`
	SortOrder   *float64 `json:"sortOrder"`
	IssueKey    string   `json:"issueKey"`
	TeamVersion int64    `json:"teamVersion"`
}

// MilestoneRequest creates a milestone, or changes one from version.
type MilestoneRequest struct {
	Version     int64    `json:"version"`
	Name        *string  `json:"name"`
	Description *string  `json:"description"`
	TargetDate  *string  `json:"targetDate"`
	SortOrder   *float64 `json:"sortOrder"`
}

// ProjectLinkRequest links a Pano doc (docId) or a URL to a project; title
// names a URL, else it is named from the URL.
type ProjectLinkRequest struct {
	URL   string `json:"url"`
	DocID string `json:"docId"`
	Title string `json:"title"`
}

// ProjectWorkspaceRequest puts one of the caller's workspaces on a project.
type ProjectWorkspaceRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceProject is a project a workspace works on, as its agent's
// workspace get lists it.
type WorkspaceProject struct {
	ID         string                      `json:"id"`
	Name       string                      `json:"name"`
	TeamKey    string                      `json:"teamKey"`
	Status     string                      `json:"status"`
	Milestones []WorkspaceProjectMilestone `json:"milestones"`
}

// WorkspaceProjectMilestone is a milestone of a WorkspaceProject.
type WorkspaceProjectMilestone struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TargetDate string `json:"targetDate"`
}
