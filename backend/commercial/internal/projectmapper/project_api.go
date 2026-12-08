// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// activeProjectStatuses are what ?status=active asks for: the statuses the
// active-project cap counts.
var activeProjectStatuses = []projectentity.ProjectStatus{
	projectentity.ProjectStatusBacklog, projectentity.ProjectStatusNotStarted, projectentity.ProjectStatusOngoing, projectentity.ProjectStatusBlocked,
}

// FromQueryToProjectStatusesEntity reads ?status=: a comma-separated list of
// statuses, or active (not archived, completed or rejected), all (all but
// archived, as none) or archived. nil and false for a name it does not know.
func FromQueryToProjectStatusesEntity(q string) ([]projectentity.ProjectStatus, bool) {
	var out []projectentity.ProjectStatus
	for _, name := range strings.Split(q, ",") {
		switch name = strings.TrimSpace(name); name {
		case "", "all":
		case "active":
			out = append(out, activeProjectStatuses...)
		default:
			s := projectentity.ParseProjectStatus(name)
			if s == projectentity.ProjectStatusUnknown {
				return nil, false
			}
			out = append(out, s)
		}
	}
	return out, true
}

// FromHTTPRequestToSearchProjectsRequestEntity reads a search of the team's
// projects: ?q=, ?status=, ?limit= and ?cursor=. nil when one is not valid.
func FromHTTPRequestToSearchProjectsRequestEntity(query func(string) string, userID, teamID int64) *projectentity.SearchProjectsRequest {
	rq := &projectentity.SearchProjectsRequest{UserID: userID, TeamID: teamID, Q: query("q")}
	statuses, ok := FromQueryToProjectStatusesEntity(query("status"))
	if !ok {
		return nil
	}
	rq.Statuses = statuses
	if l := query("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return nil
		}
		rq.Limit = n
	}
	if c := query("cursor"); c != "" {
		if rq.Cursor = monoflake.IDFromBase62(c).Int64(); rq.Cursor == 0 {
			return nil
		}
	}
	return rq
}

// FromHTTPRequestToProjectRequestView reads a project's JSON body; false
// when it is not one.
func FromHTTPRequestToProjectRequestView(body []byte, v any) bool {
	return json.Unmarshal(body, v) == nil
}

// FromProjectRequestViewToProjectFieldsEntity is the fields a request sets;
// nil when its lead is not an id.
func FromProjectRequestViewToProjectFieldsEntity(v projectview.ProjectRequest) *projectentity.ProjectFields {
	f := &projectentity.ProjectFields{
		Name: v.Name, Summary: v.Summary, Description: v.Description, Icon: v.Icon, Color: v.Color,
		Status: v.Status, Priority: v.Priority, StartDate: v.StartDate, TargetDate: v.TargetDate, SortOrder: v.SortOrder,
	}
	if v.LeadUserID != nil {
		var lead int64
		if *v.LeadUserID != "" {
			if lead = monoflake.IDFromBase62(*v.LeadUserID).Int64(); lead == 0 {
				return nil
			}
		}
		f.LeadUserID = &lead
	}
	return f
}

// FromMilestoneRequestViewToMilestoneFieldsEntity is the fields a request
// sets.
func FromMilestoneRequestViewToMilestoneFieldsEntity(v projectview.MilestoneRequest) projectentity.MilestoneFields {
	return projectentity.MilestoneFields{Name: v.Name, Description: v.Description, TargetDate: v.TargetDate, SortOrder: v.SortOrder}
}

// FromProjectLinkRequestViewToAddProjectLinkRequestEntity is the link a
// request adds; nil when its docId is not an id.
func FromProjectLinkRequestViewToAddProjectLinkRequestEntity(v projectview.ProjectLinkRequest, ref projectentity.ProjectRef) *projectentity.AddProjectLinkRequest {
	rq := &projectentity.AddProjectLinkRequest{Ref: ref, URL: strings.TrimSpace(v.URL), Title: v.Title}
	if v.DocID != "" {
		if rq.DocID = monoflake.IDFromBase62(v.DocID).Int64(); rq.DocID == 0 {
			return nil
		}
	}
	return rq
}

func idOrEmpty(id int64) string {
	if id == 0 {
		return ""
	}
	return id62(id)
}

// FromProjectEntityToView is a project as the API shows it.
func FromProjectEntityToView(p projectentity.Project) projectview.Project {
	v := projectview.Project{
		ID: id62(p.ID), TeamID: id62(p.TeamID), Name: p.Name, Summary: p.Summary, Description: p.Description, Icon: p.Icon,
		Color: p.Color.String(), Status: p.Status.String(), Priority: p.Priority.String(),
		StartDate: p.StartDate, TargetDate: p.TargetDate, SortOrder: p.SortOrder,
		CreatedBy:            fromTeamOwner(p.CreatedBy.UserID, p.CreatedBy.Name, p.CreatedBy.Picture),
		CreatedByWorkspaceID: idOrEmpty(p.CreatedByWorkspaceID), Version: p.Version,
		Counts: map[string]int64{}, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if p.Lead != nil {
		lead := fromTeamOwner(p.Lead.UserID, p.Lead.Name, p.Lead.Picture)
		v.Lead = &lead
	}
	for st, n := range p.Counts {
		v.Counts[st.String()] = n
	}
	v.Progress = projectview.ProjectProgress{Completed: p.Progress.Completed, Total: p.Progress.Total, Rejected: p.Progress.Rejected}
	v.Working = projectview.ProjectPeople{People: make([]view.TeamOwner, len(p.Working.People)), Total: p.Working.Total}
	for i, o := range p.Working.People {
		v.Working.People[i] = fromTeamOwner(o.UserID, o.Name, o.Picture)
	}
	return v
}

// FromProjectMilestoneEntityToView is a milestone as the API shows it.
func FromProjectMilestoneEntityToView(m projectentity.ProjectMilestone) projectview.ProjectMilestone {
	return projectview.ProjectMilestone{
		ID: id62(m.ID), ProjectID: id62(m.ProjectID), Name: m.Name, Description: m.Description, TargetDate: m.TargetDate,
		SortOrder: m.SortOrder, Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// FromProjectLinkEntityToView is a link as the API shows it.
func FromProjectLinkEntityToView(l projectentity.ProjectLink) projectview.ProjectLink {
	return projectview.ProjectLink{
		ID: id62(l.ID), ProjectID: id62(l.ProjectID), Kind: l.Kind.String(), Provider: l.Provider.String(),
		URL: l.URL, DocID: idOrEmpty(l.DocID), Title: l.Title,
		AddedBy:       fromTeamOwner(l.AddedBy.UserID, l.AddedBy.Name, l.AddedBy.Picture),
		ByWorkspaceID: idOrEmpty(l.ByWorkspaceID), CreatedAt: l.CreatedAt,
	}
}

// FromProjectWorkspaceEntityToView is a project's workspace as the API
// shows it.
func FromProjectWorkspaceEntityToView(w projectentity.ProjectWorkspace) projectview.ProjectWorkspace {
	return projectview.ProjectWorkspace{
		ProjectID: id62(w.ProjectID), WorkspaceID: id62(w.WorkspaceID), Name: w.Name,
		TeamWorkspaceID: id62(w.TeamWorkspaceID), SharedName: w.SharedName,
		Owner: fromTeamOwner(w.Owner.UserID, w.Owner.Name, w.Owner.Picture), CreatedAt: w.CreatedAt,
	}
}

func marshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// FromProjectPageEntityToHTTPResponse renders a page of a team's projects.
func FromProjectPageEntityToHTTPResponse(e projectentity.ProjectPage) []byte {
	out := projectview.SearchProjectsResponse{Projects: make([]projectview.Project, len(e.Projects)), NextCursor: idOrEmpty(e.NextCursor),
		Caps: projectview.ProjectTeamCaps{MaxProjects: e.Caps.MaxProjects, MaxActiveProjects: e.Caps.MaxActiveProjects,
			ProjectCount: e.Caps.ProjectCount, ActiveProjectCount: e.Caps.ActiveProjectCount}}
	for i, p := range e.Projects {
		out.Projects[i] = FromProjectEntityToView(p)
	}
	return marshal(out)
}

// FromProjectDetailEntityToHTTPResponse renders a project with its parts.
func FromProjectDetailEntityToHTTPResponse(e projectentity.ProjectDetail) []byte {
	out := projectview.ProjectResponse{
		Project: FromProjectEntityToView(e.Project), Milestones: make([]projectview.ProjectMilestone, len(e.Milestones)),
		Links: make([]projectview.ProjectLink, len(e.Links)), Workspaces: make([]projectview.ProjectWorkspace, len(e.Workspaces)),
		Caps: projectview.ProjectCaps{MaxMilestones: e.Caps.MaxMilestones, MaxLinks: e.Caps.MaxLinks, MaxWorkspaces: e.Caps.MaxWorkspaces,
			MaxIssues: e.Caps.MaxIssues, MaxLinksPerIssue: e.Caps.MaxLinksPerIssue,
			MaxBlockersPerIssue: e.Caps.MaxBlockersPerIssue},
		TeamVersion: e.TeamVersion,
	}
	for i, m := range e.Milestones {
		out.Milestones[i] = FromProjectMilestoneEntityToView(m)
	}
	for i, l := range e.Links {
		out.Links[i] = FromProjectLinkEntityToView(l)
	}
	for i, w := range e.Workspaces {
		out.Workspaces[i] = FromProjectWorkspaceEntityToView(w)
	}
	return marshal(out)
}

// FromProjectEntityToHTTPResponse renders a project alone, as a change
// answers.
func FromProjectEntityToHTTPResponse(p projectentity.Project) []byte {
	return marshal(FromProjectEntityToView(p))
}

// FromProjectMilestoneEntityToHTTPResponse renders a milestone.
func FromProjectMilestoneEntityToHTTPResponse(m projectentity.ProjectMilestone) []byte {
	return marshal(FromProjectMilestoneEntityToView(m))
}

// FromProjectLinkEntityToHTTPResponse renders a link.
func FromProjectLinkEntityToHTTPResponse(l projectentity.ProjectLink) []byte {
	return marshal(FromProjectLinkEntityToView(l))
}

// FromProjectWorkspaceEntityToHTTPResponse renders a project's workspace.
func FromProjectWorkspaceEntityToHTTPResponse(w projectentity.ProjectWorkspace) []byte {
	return marshal(FromProjectWorkspaceEntityToView(w))
}

// FromWorkspaceProjectEntitiesToHTTPResponse is a workspace's projects as
// its agent reads them.
func FromWorkspaceProjectEntitiesToHTTPResponse(ps []projectentity.WorkspaceProject) []byte {
	out := make([]projectview.WorkspaceProject, len(ps))
	for i, p := range ps {
		out[i] = projectview.WorkspaceProject{ID: id62(p.Project.ID), Name: p.Project.Name, TeamKey: p.TeamKey,
			Status: p.Project.Status.String(), Milestones: make([]projectview.WorkspaceProjectMilestone, len(p.Milestones))}
		for j, m := range p.Milestones {
			out[i].Milestones[j] = projectview.WorkspaceProjectMilestone{ID: id62(m.ID), Name: m.Name, TargetDate: string(m.TargetDate)}
		}
	}
	return marshal(out)
}
