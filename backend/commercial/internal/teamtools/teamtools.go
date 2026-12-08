// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package teamtools is what the supervisor's and the workspace's project and
// issue tools share: the fields of their payloads, which each server's
// payload embeds, how a payload becomes the request the project and issue
// controllers take, and the refusals both make. The rules, caps and limits
// are the controllers'; only the way a call names them is here.
package teamtools

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	projectmapper "github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/mustafaturan/monoflake"
)

// Payload fields, embedded by each server's payloads in the order they list
// them. A server's own fields (teamId, a status it words otherwise) sit
// between them.
type (
	// OneProject names a project.
	OneProject struct {
		ProjectID string `json:"projectId" jsonschema:"The project's id"`
	}
	// NewProject is a project's fields as a create sets them.
	NewProject struct {
		Name        string  `json:"name" jsonschema:"The project's name"`
		Summary     *string `json:"summary,omitempty" jsonschema:"One line saying what it is for"`
		Description *string `json:"description,omitempty" jsonschema:"Markdown"`
		Icon        *string `json:"icon,omitempty" jsonschema:"One emoji"`
		Color       *string `json:"color,omitempty" jsonschema:"gray, blue, purple, pink, red or sky"`
		Status      *string `json:"status,omitempty" jsonschema:"backlog (the default), notstarted, ongoing, blocked, completed or rejected"`
		Priority    *string `json:"priority,omitempty" jsonschema:"none (the default), urgent, high, medium or low"`
		LeadUserID  *string `json:"leadUserId,omitempty" jsonschema:"A team member's user id"`
		StartDate   *string `json:"startDate,omitempty" jsonschema:"A day: 2027-01-15"`
		TargetDate  *string `json:"targetDate,omitempty" jsonschema:"A day: 2027-02-01"`
	}
	// FirstProjectKey sets a team's issue key with its first project.
	FirstProjectKey struct {
		IssueKey    string `json:"issueKey,omitempty" jsonschema:"Only while the team has no key yet: 3 capital letters, set once for good, which the team's issue identifiers start with"`
		TeamVersion int64  `json:"teamVersion,omitempty" jsonschema:"With issueKey: the team's version, from the refusal that asks for the key"`
	}
	// ProjectEdit is the project an update changes and its first fields;
	// the status comes after them.
	ProjectEdit struct {
		ProjectID   string  `json:"projectId" jsonschema:"The project's id"`
		Version     int64   `json:"version" jsonschema:"The version you read: a change made since is refused, and you read it again"`
		Name        *string `json:"name,omitempty" jsonschema:"The project's name"`
		Summary     *string `json:"summary,omitempty" jsonschema:"One line saying what it is for"`
		Description *string `json:"description,omitempty" jsonschema:"Markdown"`
		Icon        *string `json:"icon,omitempty" jsonschema:"One emoji"`
		Color       *string `json:"color,omitempty" jsonschema:"gray, blue, purple, pink, red or sky"`
	}
	// ProjectPlanEdit is the fields an update changes after the status.
	ProjectPlanEdit struct {
		Priority   *string `json:"priority,omitempty" jsonschema:"none, urgent, high, medium or low"`
		LeadUserID *string `json:"leadUserId,omitempty" jsonschema:"A team member's user id; empty clears the lead"`
		StartDate  *string `json:"startDate,omitempty" jsonschema:"A day: 2027-01-15; empty clears it"`
		TargetDate *string `json:"targetDate,omitempty" jsonschema:"A day: 2027-02-01; empty clears it"`
	}
	// NewMilestone is a milestone a project gets.
	NewMilestone struct {
		ProjectID   string  `json:"projectId" jsonschema:"The project's id"`
		Name        string  `json:"name" jsonschema:"The milestone's name"`
		Description *string `json:"description,omitempty" jsonschema:"What it delivers"`
		TargetDate  *string `json:"targetDate,omitempty" jsonschema:"A day: 2027-01-20"`
	}
	// MilestoneEdit is a change to a milestone.
	MilestoneEdit struct {
		ProjectID   string   `json:"projectId" jsonschema:"The project's id"`
		MilestoneID string   `json:"milestoneId" jsonschema:"The milestone's id, from the project's get"`
		Version     int64    `json:"version" jsonschema:"The milestone's version you read"`
		Name        *string  `json:"name,omitempty" jsonschema:"The milestone's name"`
		Description *string  `json:"description,omitempty" jsonschema:"What it delivers"`
		TargetDate  *string  `json:"targetDate,omitempty" jsonschema:"A day: 2027-01-20; empty clears it"`
		SortOrder   *float64 `json:"sortOrder,omitempty" jsonschema:"Its place among the project's milestones"`
	}
	// IssueFilter is an issue search.
	IssueFilter struct {
		Q           string `json:"q,omitempty" jsonschema:"Words of a title, or an identifier like ENG-42"`
		ProjectID   string `json:"projectId,omitempty" jsonschema:"Only this project's issues"`
		MilestoneID string `json:"milestoneId,omitempty" jsonschema:"Only this milestone's issues"`
		Status      string `json:"status,omitempty" jsonschema:"Comma-separated: backlog, notstarted, ongoing, blocked, completed, rejected"`
		Priority    string `json:"priority,omitempty" jsonschema:"Comma-separated: none, urgent, high, medium, low"`
		Assignee    string `json:"assignee,omitempty" jsonschema:"me, unassigned, or a member's user id"`
		WorkedBy    string `json:"workedBy,omitempty" jsonschema:"me, or a member's user id: one of their tasks worked on it"`
		ParentID    string `json:"parentId,omitempty" jsonschema:"An issue's id for its sub-issues, or none for top-level issues only"`
		Blocked     *bool  `json:"blocked,omitempty" jsonschema:"true: issues blocked by an open issue; false: issues blocked by none"`
		Limit       int    `json:"limit,omitempty" jsonschema:"At most this many, 20 by default and 50 at most"`
		Cursor      string `json:"cursor,omitempty" jsonschema:"nextCursor of the page before"`
	}
	// OneIssue names an issue.
	OneIssue struct {
		IssueID string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
	}
	// IssueBlocker is an issue and the issue it waits on.
	IssueBlocker struct {
		IssueID   string `json:"issueId" jsonschema:"The issue that waits: its id, or its identifier like ENG-42"`
		BlockerID string `json:"blockerId" jsonschema:"The issue it waits on, of the same team: its id, or its identifier like ENG-3"`
	}
	// NewIssue is an issue's fields as a create sets them, but its project.
	NewIssue struct {
		Title          string  `json:"title" jsonschema:"The issue's title"`
		Description    *string `json:"description,omitempty" jsonschema:"Markdown"`
		Status         *string `json:"status,omitempty" jsonschema:"backlog (the default), notstarted, ongoing, blocked, completed or rejected"`
		Priority       *string `json:"priority,omitempty" jsonschema:"none (the default), urgent, high, medium or low"`
		MilestoneID    *string `json:"milestoneId,omitempty" jsonschema:"One of the project's milestones"`
		ParentID       *string `json:"parentId,omitempty" jsonschema:"A top-level issue of the same project, making this one its sub-issue"`
		AssigneeUserID *string `json:"assigneeUserId,omitempty" jsonschema:"A team member's user id"`
		DueDate        *string `json:"dueDate,omitempty" jsonschema:"A day: 2027-01-15"`
	}
	// IssueEdit is the issue an update changes and its first fields; a
	// move to another project comes after them.
	IssueEdit struct {
		IssueID     string  `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		Version     int64   `json:"version" jsonschema:"The version you read: a change made since is refused, and you read it again"`
		Title       *string `json:"title,omitempty" jsonschema:"The issue's title"`
		Description *string `json:"description,omitempty" jsonschema:"Markdown"`
		Status      *string `json:"status,omitempty" jsonschema:"backlog, notstarted, ongoing, blocked, completed or rejected; refused while a task is open on it, since it follows that task"`
		Priority    *string `json:"priority,omitempty" jsonschema:"none, urgent, high, medium or low"`
	}
	// IssuePlanEdit is the fields an update changes after the project.
	IssuePlanEdit struct {
		MilestoneID    *string `json:"milestoneId,omitempty" jsonschema:"One of its project's milestones; empty clears it"`
		ParentID       *string `json:"parentId,omitempty" jsonschema:"A top-level issue of the same project; empty makes it top level"`
		AssigneeUserID *string `json:"assigneeUserId,omitempty" jsonschema:"A team member's user id; empty clears it"`
		DueDate        *string `json:"dueDate,omitempty" jsonschema:"A day: 2027-01-15; empty clears it"`
	}
)

var (
	// ErrLeadID is a lead that is not a user id.
	ErrLeadID = errors.New("leadUserId is not a user id")
	// ErrIssueIDs is an issue field that is not an id.
	ErrIssueIDs = errors.New("projectId, milestoneId, parentId and assigneeUserId are ids, or empty to clear one")
	// ErrIssueFilter is a search filter that does not parse.
	ErrIssueFilter = errors.New("a filter is not valid: ids are ids, status and priority name theirs, assignee is me, unassigned or a member, workedBy me or a member, parentId an issue or none, blocked true or false")
	// ErrArchivedIssues is a search of an archived project's issues.
	ErrArchivedIssues = errors.New("search never lists the issues of an archived project: get one by its id or identifier")
)

// Fields is the create's fields; nil when the lead is not an id.
func (p NewProject) Fields() *projectentity.ProjectFields {
	return projectmapper.FromProjectRequestViewToProjectFieldsEntity(projectview.ProjectRequest{Name: &p.Name, Summary: p.Summary,
		Description: p.Description, Icon: p.Icon, Color: p.Color, Status: p.Status, Priority: p.Priority,
		LeadUserID: p.LeadUserID, StartDate: p.StartDate, TargetDate: p.TargetDate})
}

// ProjectChanges is the fields an update sets; nil when the lead is not
// an id. sortOrder is nil on a server that does not move projects.
func ProjectChanges(e ProjectEdit, status *string, p ProjectPlanEdit, sortOrder *float64) *projectentity.ProjectFields {
	return projectmapper.FromProjectRequestViewToProjectFieldsEntity(projectview.ProjectRequest{Name: e.Name, Summary: e.Summary,
		Description: e.Description, Icon: e.Icon, Color: e.Color, Status: status, Priority: p.Priority,
		LeadUserID: p.LeadUserID, StartDate: p.StartDate, TargetDate: p.TargetDate, SortOrder: sortOrder})
}

// Fields is the milestone's fields.
func (m NewMilestone) Fields() projectentity.MilestoneFields {
	return projectmapper.FromMilestoneRequestViewToMilestoneFieldsEntity(
		projectview.MilestoneRequest{Name: &m.Name, Description: m.Description, TargetDate: m.TargetDate})
}

// Fields is the change's fields.
func (m MilestoneEdit) Fields() projectentity.MilestoneFields {
	return projectmapper.FromMilestoneRequestViewToMilestoneFieldsEntity(
		projectview.MilestoneRequest{Name: m.Name, Description: m.Description, TargetDate: m.TargetDate, SortOrder: m.SortOrder})
}

// MilestoneRef is the milestone of the project ref names.
func (m MilestoneEdit) MilestoneRef(ref projectentity.ProjectRef) (projectentity.ProjectRef, error) {
	var err error
	ref.ID, err = PartID("milestoneId", m.MilestoneID)
	ref.Version = m.Version
	return ref, err
}

// Request is the search, as the team's search page sends it; nil when a
// filter does not parse.
func (f IssueFilter) Request(userID, teamID int64) *projectentity.SearchIssuesRequest {
	query := map[string]string{"q": f.Q, "project": f.ProjectID, "milestone": f.MilestoneID, "status": f.Status,
		"priority": f.Priority, "assignee": f.Assignee, "workedBy": f.WorkedBy, "parent": f.ParentID,
		"blocked": BoolQuery(f.Blocked), "limit": LimitText(f.Limit), "cursor": f.Cursor}
	return projectmapper.FromHTTPRequestToSearchIssuesRequestEntity(func(name string) string { return query[name] }, userID, teamID)
}

// Request is the edge from the issue that waits, ref as writes take it, to
// its blocker by id or identifier.
func (b IssueBlocker) Request(ref projectentity.IssueRef) (projectentity.IssueBlockerRequest, error) {
	rq := projectmapper.FromIssueBlockerRequestViewToIssueBlockerRequestEntity(projectview.IssueBlockerRequest{BlockerID: b.BlockerID}, ref)
	if rq == nil {
		return projectentity.IssueBlockerRequest{}, fmt.Errorf("blockerId %q is neither an id nor an identifier like ENG-3", b.BlockerID)
	}
	return *rq, nil
}

// Fields is the create's fields in projectID; nil when an id is not one.
func (n NewIssue) Fields(projectID string) *projectentity.IssueFields {
	return projectmapper.FromIssueRequestViewToIssueFieldsEntity(projectview.IssueRequest{Title: &n.Title, Description: n.Description,
		Status: n.Status, Priority: n.Priority, ProjectID: &projectID, MilestoneID: n.MilestoneID, ParentID: n.ParentID,
		AssigneeUserID: n.AssigneeUserID, DueDate: n.DueDate})
}

// IssueChanges is the fields an update sets; nil when an id is not one.
// projectID and sortOrder are nil on a server that does not move issues.
func IssueChanges(e IssueEdit, projectID *string, p IssuePlanEdit, sortOrder *float64) *projectentity.IssueFields {
	return projectmapper.FromIssueRequestViewToIssueFieldsEntity(projectview.IssueRequest{Title: e.Title, Description: e.Description,
		Status: e.Status, Priority: e.Priority, ProjectID: projectID, MilestoneID: p.MilestoneID, ParentID: p.ParentID,
		AssigneeUserID: p.AssigneeUserID, DueDate: p.DueDate, SortOrder: sortOrder})
}

// IssueRef reads an issue's id or identifier (ENG-42); nil when it is
// neither.
func IssueRef(issue string, userID int64) (*projectentity.IssueRef, error) {
	ref := projectmapper.FromPathToIssueRefEntity(issue, userID, 0, true)
	if ref == nil {
		return nil, fmt.Errorf("issueId %q is neither an issue's id nor an identifier like ENG-42", issue)
	}
	return ref, nil
}

// PartID reads the id of a project's or an issue's part, field naming it.
func PartID(field, id string) (int64, error) {
	n := monoflake.IDFromBase62(id).Int64()
	if n <= 0 {
		return 0, fmt.Errorf("%s %q is not an id", field, id)
	}
	return n, nil
}

// LimitText is a page size as a query gives it: empty for the default.
func LimitText(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// BoolQuery is an optional flag as a search's query names it: "" when it
// is not sent.
func BoolQuery(b *bool) string {
	if b == nil {
		return ""
	}
	return strconv.FormatBool(*b)
}

// Searchable refuses a search of an archived project's issues, which the
// repository lists when a search names the project.
func Searchable(p projectentity.Project) error {
	if p.Status == projectentity.ProjectStatusArchived {
		return ErrArchivedIssues
	}
	return nil
}
