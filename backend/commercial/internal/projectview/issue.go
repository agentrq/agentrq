// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectview

import (
	"time"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// IssueWorkspace is where a task of an issue works: the task's workspace,
// and the team workspace it shows in, by that name.
type IssueWorkspace struct {
	WorkspaceID     string `json:"workspaceId"`
	TeamWorkspaceID string `json:"teamWorkspaceId,omitempty"`
	Name            string `json:"name"`
}

// Issue is a team's issue. identifier is the team's key and its number,
// ENG-42, and never changes. status follows its task while one is open;
// worker and agent are the last to work on it, workspace where its current
// task is. blockedByOpen counts the open issues it waits on. description
// is left out of a search's rows.
type Issue struct {
	ID                   string          `json:"id"`
	TeamID               string          `json:"teamId"`
	Number               int64           `json:"number"`
	Identifier           string          `json:"identifier"`
	ProjectID            string          `json:"projectId"`
	ProjectName          string          `json:"projectName"`
	MilestoneID          string          `json:"milestoneId,omitempty"`
	MilestoneName        string          `json:"milestoneName,omitempty"`
	ParentID             string          `json:"parentId,omitempty"`
	Title                string          `json:"title"`
	Description          string          `json:"description,omitempty"`
	Status               string          `json:"status"`
	Priority             string          `json:"priority"`
	SortOrder            float64         `json:"sortOrder"`
	CreatedBy            view.TeamOwner  `json:"createdBy"`
	CreatedByWorkspaceID string          `json:"createdByWorkspaceId,omitempty"`
	TriggerID            string          `json:"triggerId,omitempty"`
	TaskID               string          `json:"taskId,omitempty"`
	TaskStatus           string          `json:"taskStatus,omitempty"`
	Workspace            *IssueWorkspace `json:"workspace"`
	Assignee             *view.TeamOwner `json:"assignee"`
	Worker               *view.TeamOwner `json:"worker"`
	Agent                string          `json:"agent,omitempty"`
	DueDate              string          `json:"dueDate"`
	StartedAt            *time.Time      `json:"startedAt"`
	CompletedAt          *time.Time      `json:"completedAt"`
	SubIssues            int64           `json:"subIssues"`
	SubIssuesCompleted   int64           `json:"subIssuesCompleted"`
	BlockedByOpen        int64           `json:"blockedByOpen"`
	OpenBlockers         []string        `json:"openBlockers"`
	Version              int64           `json:"version"`
	CreatedAt            time.Time       `json:"createdAt"`
	UpdatedAt            time.Time       `json:"updatedAt"`
}

// IssueTask is a task that works, or worked, on an issue.
type IssueTask struct {
	TaskID    string         `json:"taskId"`
	Title     string         `json:"title"`
	Status    string         `json:"status"`
	Owner     view.TeamOwner `json:"owner"`
	Workspace IssueWorkspace `json:"workspace"`
	Agent     string         `json:"agent,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

// IssueResponse is an issue with its parent, its sub-issues and its tasks,
// newest first; the issues it is blocked by and those it blocks, open ones
// first.
type IssueResponse struct {
	Issue     Issue          `json:"issue"`
	Parent    *Issue         `json:"parent"`
	SubIssues []Issue        `json:"subIssues"`
	Tasks     []IssueTask    `json:"tasks"`
	Links     []IssueLink    `json:"links"`
	BlockedBy []IssueBlocker `json:"blockedBy"`
	Blocks    []IssueBlocker `json:"blocks"`
}

// IssueBlocker is an issue at the other end of a "blocked by" edge. It is
// open while its status is backlog, notstarted, ongoing or blocked.
type IssueBlocker struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	ProjectID  string `json:"projectId"`
}

// IssueBlockerRequest names the issue another waits on: its id, or its
// identifier like ENG-3.
type IssueBlockerRequest struct {
	BlockerID string `json:"blockerId"`
}

// IssueCycleResponse refuses an edge that would close a loop: path is the
// identifiers from the blocker to the issue that would wait on it, each
// already waiting on the next.
type IssueCycleResponse struct {
	Error struct {
		Message string   `json:"message"`
		Code    string   `json:"code"`
		Path    []string `json:"path"`
	} `json:"error"`
}

// IssueLink is an issue's link, as the issue page's Links section groups
// it: a Pano doc (docId, its title now) or a URL. kind is task,
// pullRequest, issue, run, pano or external; provider agentrq, github,
// gitlab or other; source manual or auto. taskId is the task a task link
// names. fromTaskId is the task an auto link was found in, fromTaskTitle
// its title while it still works on the issue. addedBy is the member, or
// that task's owner; agent and workspace the agent and team workspace that
// wrote it.
type IssueLink struct {
	ID            string         `json:"id"`
	IssueID       string         `json:"issueId"`
	Kind          string         `json:"kind"`
	Provider      string         `json:"provider"`
	URL           string         `json:"url,omitempty"`
	DocID         string         `json:"docId,omitempty"`
	TaskID        string         `json:"taskId,omitempty"`
	Title         string         `json:"title"`
	Source        string         `json:"source"`
	FromTaskID    string         `json:"fromTaskId,omitempty"`
	FromTaskTitle string         `json:"fromTaskTitle,omitempty"`
	AddedBy       view.TeamOwner `json:"addedBy"`
	ByWorkspaceID string         `json:"byWorkspaceId,omitempty"`
	Agent         string         `json:"agent,omitempty"`
	Workspace     string         `json:"workspace,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}

// IssueLinkRequest adds a Pano doc (docId) or a URL to an issue; title is
// the URL's name, its page's otherwise.
type IssueLinkRequest struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	DocID string `json:"docId"`
}

// SearchIssuesResponse is a page of a team's issues; nextCursor is empty on
// the last.
type SearchIssuesResponse struct {
	Issues     []Issue `json:"issues"`
	NextCursor string  `json:"nextCursor"`
}

// IssueActivity is a row of an issue's history. from and to name what moved:
// a status, a priority, a member, a project, a milestone, a parent's
// identifier; fromId and toId are their ids. taskId, taskTitle and workspace
// are a linked or unlinked task's.
type IssueActivity struct {
	ID            string         `json:"id"`
	IssueID       string         `json:"issueId"`
	Action        string         `json:"action"`
	Actor         view.TeamOwner `json:"actor"`
	ByWorkspaceID string         `json:"byWorkspaceId,omitempty"`
	Agent         string         `json:"agent,omitempty"`
	FromID        string         `json:"fromId,omitempty"`
	ToID          string         `json:"toId,omitempty"`
	From          string         `json:"from"`
	To            string         `json:"to"`
	TaskID        string         `json:"taskId,omitempty"`
	TaskTitle     string         `json:"taskTitle,omitempty"`
	Workspace     string         `json:"workspace,omitempty"`
	LinkID        string         `json:"linkId,omitempty"`
	LinkKind      string         `json:"linkKind,omitempty"`
	LinkTitle     string         `json:"linkTitle,omitempty"`
	LinkURL       string         `json:"linkUrl,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}

// IssueHistoryResponse is a page of an issue's history, oldest first;
// nextCursor is empty on the last.
type IssueHistoryResponse struct {
	Activities []IssueActivity `json:"activities"`
	NextCursor string          `json:"nextCursor"`
}

// IssueRequest creates an issue, or changes one from version. A field left
// out is left as it is; "" clears an id or the due date.
type IssueRequest struct {
	Version        int64    `json:"version"`
	Title          *string  `json:"title"`
	Description    *string  `json:"description"`
	Status         *string  `json:"status"`
	Priority       *string  `json:"priority"`
	ProjectID      *string  `json:"projectId"`
	MilestoneID    *string  `json:"milestoneId"`
	ParentID       *string  `json:"parentId"`
	AssigneeUserID *string  `json:"assigneeUserId"`
	DueDate        *string  `json:"dueDate"`
	SortOrder      *float64 `json:"sortOrder"`
}

// WorkOnIssueRequest starts a task on an issue in workspaceId, one of the
// caller's, with the New Task form's choices.
type WorkOnIssueRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Assignee         string `json:"assignee"`
	AllowAllCommands bool   `json:"allowAllCommands"`
	ClearContext     bool   `json:"clearContext"`
	ChosenAgent      string `json:"chosenAgent"`
	ChosenModel      string `json:"chosenModel"`
	ChosenEffort     string `json:"chosenEffort"`
	// Title and Body replace the task's own when given: the issue's title,
	// and its identifier, link and description.
	Title string  `json:"title"`
	Body  *string `json:"body"`
}

// WorkOnIssueResponse is the issue with the task started on it, the task as
// the team sees it, its workspace, and the workspace put on the project for
// it (empty for none).
type WorkOnIssueResponse struct {
	Issue             IssueResponse      `json:"issue"`
	Task              view.TeamTask      `json:"task"`
	Workspace         view.TeamWorkspace `json:"workspace"`
	MappedWorkspaceID string             `json:"mappedWorkspaceId,omitempty"`
	// OpenBlockers are the issues it still waits on: the task started
	// anyway.
	OpenBlockers []IssueBlocker `json:"openBlockers,omitempty"`
}
