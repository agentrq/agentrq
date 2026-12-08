// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectentity

import (
	"errors"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// IssueStatus is an issue's status: the task statuses plus backlog. 0 is
// unknown: a name the API does not know parses to it, and the controller
// refuses it. Appended, never renumbered.
type IssueStatus uint8

const (
	IssueStatusUnknown IssueStatus = iota
	IssueStatusBacklog
	IssueStatusNotStarted
	IssueStatusOngoing
	IssueStatusBlocked
	IssueStatusCompleted
	IssueStatusRejected
)

func (s IssueStatus) String() string {
	switch s {
	case IssueStatusBacklog:
		return "backlog"
	case IssueStatusNotStarted:
		return "notstarted"
	case IssueStatusOngoing:
		return "ongoing"
	case IssueStatusBlocked:
		return "blocked"
	case IssueStatusCompleted:
		return "completed"
	case IssueStatusRejected:
		return "rejected"
	}
	return "unknown"
}

// ParseIssueStatus reads a status's name; unknown for any other.
func ParseIssueStatus(name string) IssueStatus {
	switch name {
	case "backlog":
		return IssueStatusBacklog
	case "notstarted":
		return IssueStatusNotStarted
	case "ongoing":
		return IssueStatusOngoing
	case "blocked":
		return IssueStatusBlocked
	case "completed":
		return IssueStatusCompleted
	case "rejected":
		return IssueStatusRejected
	}
	return IssueStatusUnknown
}

// IssueAction is what a row of an issue's history records. Appended, never
// renumbered.
type IssueAction uint8

const (
	IssueActionUnknown IssueAction = iota
	IssueActionCreated
	IssueActionStatusChanged
	IssueActionAssigneeChanged
	IssueActionTaskLinked
	IssueActionTaskUnlinked
	IssueActionLinkAdded
	IssueActionLinkRemoved
	IssueActionPriorityChanged
	IssueActionProjectChanged
	IssueActionMilestoneChanged
	IssueActionParentChanged
	IssueActionEdited
	IssueActionBlockedByAdded
	IssueActionBlockedByRemoved
	IssueActionBlocksAdded
	IssueActionBlocksRemoved
)

func (a IssueAction) String() string {
	switch a {
	case IssueActionCreated:
		return "created"
	case IssueActionStatusChanged:
		return "statusChanged"
	case IssueActionAssigneeChanged:
		return "assigneeChanged"
	case IssueActionTaskLinked:
		return "taskLinked"
	case IssueActionTaskUnlinked:
		return "taskUnlinked"
	case IssueActionLinkAdded:
		return "linkAdded"
	case IssueActionLinkRemoved:
		return "linkRemoved"
	case IssueActionPriorityChanged:
		return "priorityChanged"
	case IssueActionProjectChanged:
		return "projectChanged"
	case IssueActionMilestoneChanged:
		return "milestoneChanged"
	case IssueActionParentChanged:
		return "parentChanged"
	case IssueActionEdited:
		return "edited"
	case IssueActionBlockedByAdded:
		return "blockedByAdded"
	case IssueActionBlockedByRemoved:
		return "blockedByRemoved"
	case IssueActionBlocksAdded:
		return "blocksAdded"
	case IssueActionBlocksRemoved:
		return "blocksRemoved"
	}
	return "unknown"
}

// IssueWorkspace is where an issue's current task, or a task of an issue,
// works: the task's workspace and the team workspace it shows in.
type IssueWorkspace struct {
	WorkspaceID     int64
	TeamWorkspaceID int64
	Name            string
}

// Issue is a team's issue as its members see it, with what a row shows.
// Identifier is the team's key and the number, ENG-42. Worker is the last
// person to work on it (the current task's owner), Agent the last agent;
// Workspace is the current task's. SubIssues and SubIssuesCompleted count
// its sub-issues; BlockedByOpen the open issues it waits on. Description is
// empty in a search's rows.
type Issue struct {
	ID                   int64
	TeamID               int64
	Number               int64
	Identifier           string
	ProjectID            int64
	ProjectName          string
	MilestoneID          int64
	MilestoneName        string
	ParentID             int64
	Title                string
	Description          string
	Status               IssueStatus
	Priority             IssuePriority
	SortOrder            float64
	CreatedBy            entity.TeamOwner
	CreatedByWorkspaceID int64
	TriggerID            int64
	TaskID               int64
	TaskStatus           string
	Workspace            *IssueWorkspace
	Assignee             *entity.TeamOwner
	Worker               *entity.TeamOwner
	Agent                string
	DueDate              Day
	StartedAt            *time.Time
	CompletedAt          *time.Time
	SubIssues            int64
	SubIssuesCompleted   int64
	BlockedByOpen        int64
	OpenBlockers         []string // the first three open blockers' identifiers, by number
	Version              int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// IssueBlocker is an issue at the other end of a "blocked by" edge: one the
// issue waits on, or one waiting on it. It is open while its status is
// backlog, notstarted, ongoing or blocked.
type IssueBlocker struct {
	ID         int64
	Identifier string
	Title      string
	Status     IssueStatus
	ProjectID  int64
}

// Open is whether the issue is not done yet: a blocker that is still holds
// the issues waiting on it.
func (b IssueBlocker) Open() bool {
	switch b.Status {
	case IssueStatusBacklog, IssueStatusNotStarted, IssueStatusOngoing, IssueStatusBlocked:
		return true
	}
	return false
}

// IssueBlockerRequest makes the issue Ref.IssueID wait on Blocker, or stop
// waiting on it: an issue of the same team by its id or its identifier.
type IssueBlockerRequest struct {
	Ref     IssueRef
	Blocker IssueRef
}

// IssueCycleError refuses an edge that would close a loop: Path is the
// identifiers from the blocker to the issue that would wait on it, each
// already waiting on the next.
type IssueCycleError struct {
	Message string
	Path    []string
}

func (e *IssueCycleError) Error() string { return e.Message }

// IssueTask is a task working on an issue, as the issue page lists it.
type IssueTask struct {
	TaskID    int64
	Title     string
	Status    string
	Owner     entity.TeamOwner
	Workspace IssueWorkspace
	Agent     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IssueDetail is an issue with its parent, sub-issues and the tasks that
// worked on it, newest first; the issues it waits on (BlockedBy) and those
// waiting on it (Blocks), open ones first.
type IssueDetail struct {
	Issue     Issue
	Parent    *Issue
	SubIssues []Issue
	Tasks     []IssueTask
	Links     []IssueLink
	BlockedBy []IssueBlocker
	Blocks    []IssueBlocker
}

// IssueLinkSource is how a link reached an issue: added by a member, or
// copied from one of its tasks.
type IssueLinkSource uint8

const (
	IssueLinkSourceUnknown IssueLinkSource = iota
	IssueLinkSourceManual
	IssueLinkSourceAuto
)

func (s IssueLinkSource) String() string {
	switch s {
	case IssueLinkSourceManual:
		return "manual"
	case IssueLinkSourceAuto:
		return "auto"
	}
	return "unknown"
}

// IssueLink is an issue's link: a Pano doc (DocID) or a URL. FromTaskID is
// the task an auto link was found in, FromTaskTitle its title while it
// still works on the issue; AddedBy the member, or that task's owner;
// Agent and Workspace the agent and team workspace that wrote it.
type IssueLink struct {
	ID            int64
	IssueID       int64
	Kind          LinkKind
	Provider      LinkProvider
	URL           string
	DocID         int64
	TaskID        int64
	Title         string
	Source        IssueLinkSource
	FromTaskID    int64
	FromTaskTitle string
	AddedBy       entity.TeamOwner
	ByWorkspaceID int64
	Agent         string
	Workspace     string
	CreatedAt     time.Time
}

// AddIssueLinkRequest adds a Pano doc (DocID) or a URL, with an optional
// title, to a team's issue (Ref.IssueID).
type AddIssueLinkRequest struct {
	Ref   IssueRef
	URL   string
	Title string
	DocID int64
}

// IssueActivity is a row of an issue's history. From and To are the values
// it moved between, by name: a status, a priority, a member, a project, a
// milestone, a parent's identifier; TaskID and TaskTitle for a linked task.
type IssueActivity struct {
	ID            int64
	IssueID       int64
	Action        IssueAction
	Actor         entity.TeamOwner
	ByWorkspaceID int64
	Agent         string
	FromID        int64
	ToID          int64
	From          string
	To            string
	TaskID        int64
	TaskTitle     string
	Workspace     string
	// LinkID, LinkKind, LinkTitle and LinkURL are an added or removed
	// link's.
	LinkID    int64
	LinkKind  LinkKind
	LinkTitle string
	LinkURL   string
	CreatedAt time.Time
}

// IssueActivityPage is a page of an issue's history; NextCursor is 0 on the
// last.
type IssueActivityPage struct {
	Activities []IssueActivity
	NextCursor int64
}

// IssuePage is a page of a team's issues; NextCursor is 0 on the last.
type IssuePage struct {
	Issues     []Issue
	NextCursor int64
}

// IssueAssignee picks issues by assignee: anyone (none set), unassigned, or
// a member (Me resolved to the caller by the mapper).
type IssueAssignee struct {
	Unassigned bool
	UserID     int64
}

// SearchIssuesRequest searches a team's issues: Q in their titles, or an
// identifier like ENG-42; any of Statuses and Priorities; in a project
// (none: every project of the team but archived ones), milestone or under a
// parent (TopLevel: none of the sub-issues); assigned to, or worked on by
// (WorkedBy, a member); waiting on an open blocker or not (Blocked, when
// set); Limit of them after Cursor, an issue id.
type SearchIssuesRequest struct {
	UserID    int64
	TeamID    int64
	Q         string
	ProjectID int64
	// ProjectIDs, when ProjectID is 0, keeps the search to these projects.
	ProjectIDs  []int64
	MilestoneID int64
	ParentID    int64
	TopLevel    bool
	Statuses    []IssueStatus
	Priorities  []IssuePriority
	Assignee    IssueAssignee
	WorkedBy    int64
	Blocked     *bool
	Limit       int
	Cursor      int64
}

// IssueFields are an issue's settable fields. On an update a nil field is
// left as it is; on a create it takes its default. 0 clears an id (no
// milestone, no parent, no assignee); "" clears the due date.
type IssueFields struct {
	Title          *string
	Description    *string
	Status         *string
	Priority       *string
	ProjectID      *int64
	MilestoneID    *int64
	ParentID       *int64
	AssigneeUserID *int64
	DueDate        *Day
	SortOrder      *float64
}

// CreateIssueRequest creates an issue in a team's project (Fields.ProjectID).
type CreateIssueRequest struct {
	UserID int64
	TeamID int64
	Fields IssueFields
}

// TriggeredIssueRequest creates an issue in a project for an event's
// trigger, as its owner, UserID: TriggerID is the event's id, as a
// triggered task's is.
type TriggeredIssueRequest struct {
	UserID      int64
	ProjectID   int64
	TriggerID   int64
	Title       string
	Description string
}

// UpdateIssueRequest changes an issue from Version.
type UpdateIssueRequest struct {
	UserID  int64
	TeamID  int64
	IssueID int64
	Version int64
	Fields  IssueFields
}

// IssueRef names a team's issue, by its id or its identifier (Key, Number),
// as the member UserID; ID is a part of it (a task), Version the one read,
// for a change; Limit and Cursor page its history.
type IssueRef struct {
	UserID  int64
	TeamID  int64
	IssueID int64
	Key     string
	Number  int64
	ID      int64
	Version int64
	Limit   int
	Cursor  int64
}

// WorkOnIssueRequest starts a task on an issue in one of the caller's
// workspaces, put on the issue's project if it is not yet. Task carries the
// New Task form's choices: assignee, agent, model, reasoning level, allow
// all commands and clear context.
type WorkOnIssueRequest struct {
	Ref         IssueRef
	WorkspaceID int64
	Task        entity.Task
	// Title and Body, when given, replace the task's own: the issue's
	// title, and its identifier, link and description.
	Title string
	Body  *string
	// BySupervisor says the supervisor's issue tool starts it, so the task
	// is put down to the supervisor workspace, as its task tool's are.
	BySupervisor bool
}

// WorkOnIssueResponse is the issue after the task started on it, the task,
// and the workspace put on the project, 0 for none.
type WorkOnIssueResponse struct {
	Issue           IssueDetail
	Task            entity.Task
	Workspace       entity.TeamWorkspace
	MappedWorkspace int64
}

// IssueWork makes a new task work on an issue (CreateTaskRequest.Issue): a
// team's issue, and the cap on its project's workspaces, for a workspace
// put on it.
type IssueWork struct {
	TeamID        int64
	IssueID       int64
	MaxWorkspaces int64
	// MappedWorkspace and ProjectID are filled in once the task is created:
	// the workspace put on the project, 0 for none.
	MappedWorkspace int64
	ProjectID       int64
}

// ProjectProgress is how far a project's issues are: completed out of all
// but rejected (Total), and how many are rejected.
type ProjectProgress struct {
	Completed int64
	Total     int64
	Rejected  int64
}

// ProjectPeople are the members working on a project now, the owners of
// open tasks of its issues: up to three, the latest active first, and how
// many there are.
type ProjectPeople struct {
	People []entity.TeamOwner
	Total  int64
}

// ErrIssueTaskStatus refuses a task for an issue that would not start as
// notstarted: a cron task cannot work on an issue.
var ErrIssueTaskStatus = errors.New("a task working on an issue starts as notstarted, never as a cron")
