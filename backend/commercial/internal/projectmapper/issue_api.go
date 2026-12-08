// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// issueIdentifier is an issue's identifier in a path: ENG-42, any case.
var issueIdentifier = regexp.MustCompile(`^([A-Za-z]{3})-([1-9][0-9]{0,17})$`)

// FromPathToIssueRefEntity is the issue a path names, by its id or by its
// identifier (ENG-42), as the member userID; nil when it is neither. An
// identifier is read only where allowed.
func FromPathToIssueRefEntity(param string, userID, teamID int64, identifier bool) *projectentity.IssueRef {
	ref := &projectentity.IssueRef{UserID: userID, TeamID: teamID}
	if m := issueIdentifier.FindStringSubmatch(param); m != nil {
		if !identifier {
			return nil
		}
		ref.Key = strings.ToUpper(m[1])
		ref.Number, _ = strconv.ParseInt(m[2], 10, 64)
		return ref
	}
	if ref.IssueID = monoflake.IDFromBase62(param).Int64(); ref.IssueID == 0 {
		return nil
	}
	return ref
}

// idList reads a comma-separated list with parse; false when one does not
// parse.
func idList[T any](q string, parse func(string) (T, bool)) ([]T, bool) {
	var out []T
	for _, name := range strings.Split(q, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		v, ok := parse(name)
		if !ok {
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

func parseIssueStatus(name string) (projectentity.IssueStatus, bool) {
	s := projectentity.ParseIssueStatus(name)
	return s, s != projectentity.IssueStatusUnknown
}

// member reads a member in a query: me, or an id; ok is false for neither.
func member(q string, me int64) (int64, bool) {
	if q == "me" {
		return me, true
	}
	id := monoflake.IDFromBase62(q).Int64()
	return id, id != 0
}

// optionalID reads an id in a query; 0 when it is empty, ok false when it
// is not an id.
func optionalID(q string) (int64, bool) {
	if q == "" {
		return 0, true
	}
	id := monoflake.IDFromBase62(q).Int64()
	return id, id != 0
}

// FromHTTPRequestToSearchIssuesRequestEntity reads a search of the team's
// issues: ?q= (words of a title, or an identifier), ?project=, ?milestone=,
// ?status= and ?priority= (comma-separated), ?assignee= (me, unassigned or
// a member), ?workedBy= (me or a member), ?parent= (an issue, or none for
// top-level issues only), ?blocked= (true: waiting on an open issue; false:
// on none), ?limit= and ?cursor=. nil when one is not valid.
func FromHTTPRequestToSearchIssuesRequestEntity(query func(string) string, userID, teamID int64) *projectentity.SearchIssuesRequest {
	rq := &projectentity.SearchIssuesRequest{UserID: userID, TeamID: teamID, Q: query("q")}
	var ok bool
	for _, p := range []struct {
		q  string
		to *int64
	}{{"project", &rq.ProjectID}, {"milestone", &rq.MilestoneID}, {"cursor", &rq.Cursor}} {
		if *p.to, ok = optionalID(query(p.q)); !ok {
			return nil
		}
	}
	if rq.Statuses, ok = idList(query("status"), parseIssueStatus); !ok {
		return nil
	}
	if rq.Priorities, ok = idList(query("priority"), projectentity.ParseIssuePriority); !ok {
		return nil
	}
	switch a := query("assignee"); a {
	case "":
	case "unassigned":
		rq.Assignee.Unassigned = true
	default:
		if rq.Assignee.UserID, ok = member(a, userID); !ok {
			return nil
		}
	}
	if w := query("workedBy"); w != "" {
		if rq.WorkedBy, ok = member(w, userID); !ok {
			return nil
		}
	}
	switch p := query("parent"); p {
	case "none":
		rq.TopLevel = true
	default:
		if rq.ParentID, ok = optionalID(p); !ok {
			return nil
		}
	}
	switch b := query("blocked"); b {
	case "":
	case "true", "false":
		blocked := b == "true"
		rq.Blocked = &blocked
	default:
		return nil
	}
	if l := query("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return nil
		}
		rq.Limit = n
	}
	return rq
}

// optionalIDField is an id a body sets: nil when left out, 0 when "", and
// false when it is not an id.
func optionalIDField(s *string) (*int64, bool) {
	if s == nil {
		return nil, true
	}
	var id int64
	if *s != "" {
		if id = monoflake.IDFromBase62(*s).Int64(); id == 0 {
			return nil, false
		}
	}
	return &id, true
}

// FromIssueRequestViewToIssueFieldsEntity is the fields a request sets; nil
// when one of its ids is not an id.
func FromIssueRequestViewToIssueFieldsEntity(v projectview.IssueRequest) *projectentity.IssueFields {
	f := &projectentity.IssueFields{Title: v.Title, Description: v.Description, Status: v.Status, Priority: v.Priority,
		DueDate: v.DueDate, SortOrder: v.SortOrder}
	var ok bool
	for _, p := range []struct {
		from *string
		to   **int64
	}{{v.ProjectID, &f.ProjectID}, {v.MilestoneID, &f.MilestoneID}, {v.ParentID, &f.ParentID}, {v.AssigneeUserID, &f.AssigneeUserID}} {
		if *p.to, ok = optionalIDField(p.from); !ok {
			return nil
		}
	}
	return f
}

// FromWorkOnIssueRequestViewToWorkOnIssueRequestEntity is the task a
// request starts on the issue ref; nil when its workspace is not an id.
func FromWorkOnIssueRequestViewToWorkOnIssueRequestEntity(v projectview.WorkOnIssueRequest, ref projectentity.IssueRef) *projectentity.WorkOnIssueRequest {
	ws := monoflake.IDFromBase62(v.WorkspaceID).Int64()
	if ws <= 0 {
		return nil
	}
	return &projectentity.WorkOnIssueRequest{Ref: ref, WorkspaceID: ws, Task: entity.Task{
		Assignee: v.Assignee, AllowAllCommands: v.AllowAllCommands, ClearContext: v.ClearContext,
		ChosenAgent: v.ChosenAgent, ChosenModel: v.ChosenModel, ChosenEffort: v.ChosenEffort,
	}, Title: v.Title, Body: v.Body}
}

func fromTeamOwnerEntity(o entity.TeamOwner) view.TeamOwner {
	return fromTeamOwner(o.UserID, o.Name, o.Picture)
}

func fromOptionalTeamOwnerEntity(o *entity.TeamOwner) *view.TeamOwner {
	if o == nil {
		return nil
	}
	v := fromTeamOwnerEntity(*o)
	return &v
}

func fromIssueWorkspaceEntity(w projectentity.IssueWorkspace) projectview.IssueWorkspace {
	return projectview.IssueWorkspace{WorkspaceID: id62(w.WorkspaceID), TeamWorkspaceID: idOrEmpty(w.TeamWorkspaceID), Name: w.Name}
}

// FromIssueEntityToView is an issue as the API shows it.
func FromIssueEntityToView(i projectentity.Issue) projectview.Issue {
	v := projectview.Issue{
		ID: id62(i.ID), TeamID: id62(i.TeamID), Number: i.Number, Identifier: i.Identifier, ProjectID: id62(i.ProjectID),
		ProjectName: i.ProjectName, MilestoneID: idOrEmpty(i.MilestoneID), MilestoneName: i.MilestoneName,
		ParentID: idOrEmpty(i.ParentID), Title: i.Title, Description: i.Description, Status: i.Status.String(),
		Priority: i.Priority.String(), SortOrder: i.SortOrder, CreatedBy: fromTeamOwnerEntity(i.CreatedBy),
		CreatedByWorkspaceID: idOrEmpty(i.CreatedByWorkspaceID), TriggerID: idOrEmpty(i.TriggerID), TaskID: idOrEmpty(i.TaskID), TaskStatus: i.TaskStatus,
		Assignee: fromOptionalTeamOwnerEntity(i.Assignee), Worker: fromOptionalTeamOwnerEntity(i.Worker), Agent: i.Agent,
		DueDate: i.DueDate, StartedAt: i.StartedAt, CompletedAt: i.CompletedAt, SubIssues: i.SubIssues,
		SubIssuesCompleted: i.SubIssuesCompleted, BlockedByOpen: i.BlockedByOpen, OpenBlockers: orEmpty(i.OpenBlockers), Version: i.Version, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
	}
	if i.Workspace != nil {
		w := fromIssueWorkspaceEntity(*i.Workspace)
		v.Workspace = &w
	}
	return v
}

func fromIssueEntities(is []projectentity.Issue) []projectview.Issue {
	out := make([]projectview.Issue, len(is))
	for n, i := range is {
		out[n] = FromIssueEntityToView(i)
	}
	return out
}

// FromIssueDetailEntityToView is an issue with its parent, sub-issues and
// tasks.
func FromIssueDetailEntityToView(d projectentity.IssueDetail) projectview.IssueResponse {
	out := projectview.IssueResponse{Issue: FromIssueEntityToView(d.Issue), SubIssues: fromIssueEntities(d.SubIssues),
		Tasks: make([]projectview.IssueTask, len(d.Tasks)), Links: make([]projectview.IssueLink, len(d.Links)),
		BlockedBy: fromIssueBlockerEntities(d.BlockedBy), Blocks: fromIssueBlockerEntities(d.Blocks)}
	for n, l := range d.Links {
		out.Links[n] = FromIssueLinkEntityToView(l)
	}
	if d.Parent != nil {
		p := FromIssueEntityToView(*d.Parent)
		out.Parent = &p
	}
	for n, t := range d.Tasks {
		out.Tasks[n] = projectview.IssueTask{TaskID: id62(t.TaskID), Title: t.Title, Status: t.Status, Owner: fromTeamOwnerEntity(t.Owner),
			Workspace: fromIssueWorkspaceEntity(t.Workspace), Agent: t.Agent, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
	}
	return out
}

func fromIssueBlockerEntities(bs []projectentity.IssueBlocker) []projectview.IssueBlocker {
	out := make([]projectview.IssueBlocker, len(bs))
	for n, b := range bs {
		out[n] = projectview.IssueBlocker{ID: id62(b.ID), Identifier: b.Identifier, Title: b.Title, Status: b.Status.String(), ProjectID: id62(b.ProjectID)}
	}
	return out
}

// FromIssueDetailEntityToHTTPResponse renders an issue with its parts.
func FromIssueDetailEntityToHTTPResponse(d projectentity.IssueDetail) []byte {
	return marshal(FromIssueDetailEntityToView(d))
}

// FromIssueEntityToHTTPResponse renders an issue alone, as a change answers.
func FromIssueEntityToHTTPResponse(i projectentity.Issue) []byte {
	return marshal(FromIssueEntityToView(i))
}

// FromIssuePageEntityToHTTPResponse renders a page of a team's issues.
func FromIssuePageEntityToHTTPResponse(p projectentity.IssuePage) []byte {
	return marshal(projectview.SearchIssuesResponse{Issues: fromIssueEntities(p.Issues), NextCursor: idOrEmpty(p.NextCursor)})
}

// FromIssueActivityPageEntityToHTTPResponse renders a page of an issue's
// history.
func FromIssueActivityPageEntityToHTTPResponse(p projectentity.IssueActivityPage) []byte {
	out := projectview.IssueHistoryResponse{Activities: make([]projectview.IssueActivity, len(p.Activities)), NextCursor: idOrEmpty(p.NextCursor)}
	for n, a := range p.Activities {
		out.Activities[n] = projectview.IssueActivity{
			ID: id62(a.ID), IssueID: id62(a.IssueID), Action: a.Action.String(), Actor: fromTeamOwnerEntity(a.Actor),
			ByWorkspaceID: idOrEmpty(a.ByWorkspaceID), Agent: a.Agent, From: a.From, To: a.To,
			TaskID: idOrEmpty(a.TaskID), TaskTitle: a.TaskTitle, Workspace: a.Workspace, LinkID: idOrEmpty(a.LinkID),
			LinkTitle: a.LinkTitle, LinkURL: a.LinkURL, CreatedAt: a.CreatedAt,
		}
		if a.LinkID != 0 {
			out.Activities[n].LinkKind = a.LinkKind.String()
		}
		// Only ids are rendered as ids: a status or a priority is its name.
		switch a.Action {
		case projectentity.IssueActionAssigneeChanged, projectentity.IssueActionProjectChanged, projectentity.IssueActionMilestoneChanged,
			projectentity.IssueActionParentChanged, projectentity.IssueActionTaskLinked, projectentity.IssueActionTaskUnlinked,
			projectentity.IssueActionBlockedByAdded, projectentity.IssueActionBlockedByRemoved, projectentity.IssueActionBlocksAdded, projectentity.IssueActionBlocksRemoved:
			out.Activities[n].FromID, out.Activities[n].ToID = idOrEmpty(a.FromID), idOrEmpty(a.ToID)
		}
	}
	return marshal(out)
}

// FromWorkOnIssueResponseEntityToHTTPResponse renders the issue and the task
// started on it, the task as team teamID sees it: its files through the
// team's route.
func FromWorkOnIssueResponseEntityToHTTPResponse(r projectentity.WorkOnIssueResponse, teamID int64) []byte {
	var open []projectentity.IssueBlocker
	for _, b := range r.Issue.BlockedBy {
		if b.Open() {
			open = append(open, b)
		}
	}
	return marshal(projectview.WorkOnIssueResponse{
		Issue: FromIssueDetailEntityToView(r.Issue), Task: mapper.FromTaskViewToTeamTaskView(mapper.FromEntityTaskToView(r.Task), r.Workspace, teamID),
		Workspace: mapper.FromTeamWorkspaceEntityToView(r.Workspace), MappedWorkspaceID: idOrEmpty(r.MappedWorkspace),
		OpenBlockers: fromIssueBlockerEntities(open),
	})
}

// FromIssueLinkRequestViewToAddIssueLinkRequestEntity is the link a request
// adds; nil when its docId is not an id.
func FromIssueLinkRequestViewToAddIssueLinkRequestEntity(v projectview.IssueLinkRequest, ref projectentity.IssueRef) *projectentity.AddIssueLinkRequest {
	rq := &projectentity.AddIssueLinkRequest{Ref: ref, URL: strings.TrimSpace(v.URL), Title: v.Title}
	if v.DocID != "" {
		if rq.DocID = monoflake.IDFromBase62(v.DocID).Int64(); rq.DocID <= 0 {
			return nil
		}
	}
	return rq
}

// FromIssueLinkEntityToView is an issue's link as the API shows it.
func FromIssueLinkEntityToView(l projectentity.IssueLink) projectview.IssueLink {
	return projectview.IssueLink{
		ID: id62(l.ID), IssueID: id62(l.IssueID), Kind: l.Kind.String(), Provider: l.Provider.String(), URL: l.URL,
		DocID: idOrEmpty(l.DocID), TaskID: idOrEmpty(l.TaskID), Title: l.Title, Source: l.Source.String(),
		FromTaskID: idOrEmpty(l.FromTaskID), FromTaskTitle: l.FromTaskTitle, AddedBy: fromTeamOwnerEntity(l.AddedBy),
		ByWorkspaceID: idOrEmpty(l.ByWorkspaceID), Agent: l.Agent, Workspace: l.Workspace, CreatedAt: l.CreatedAt,
	}
}

// FromIssueLinkEntityToHTTPResponse renders an issue's link.
func FromIssueLinkEntityToHTTPResponse(l projectentity.IssueLink) []byte {
	return marshal(FromIssueLinkEntityToView(l))
}

// FromIssueBlockerRequestViewToIssueBlockerRequestEntity is the edge a
// request names from the issue ref: its blocker by id or identifier (ENG-3);
// nil when it is neither.
func FromIssueBlockerRequestViewToIssueBlockerRequestEntity(v projectview.IssueBlockerRequest, ref projectentity.IssueRef) *projectentity.IssueBlockerRequest {
	b := FromPathToIssueRefEntity(strings.TrimSpace(v.BlockerID), ref.UserID, ref.TeamID, true)
	if b == nil {
		return nil
	}
	return &projectentity.IssueBlockerRequest{Ref: ref, Blocker: *b}
}

// FromIssueCycleErrorToHTTPResponse renders the refusal of an edge that
// would close a loop, with the chain already there.
func FromIssueCycleErrorToHTTPResponse(e *projectentity.IssueCycleError) []byte {
	var v projectview.IssueCycleResponse
	v.Error.Message, v.Error.Code, v.Error.Path = e.Message, "cycle", e.Path
	return marshal(v)
}

// orEmpty is a list the API always shows, [] when it holds nothing.
func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// FromEventIssueEntitiesToViews is the issues an event's triggers created,
// as the event's page lists them: without their descriptions.
func FromEventIssueEntitiesToViews(issues []projectentity.Issue) []projectview.Issue {
	out := make([]projectview.Issue, len(issues))
	for i, iss := range issues {
		out[i] = FromIssueEntityToView(iss)
		out[i].Description = ""
	}
	return out
}
