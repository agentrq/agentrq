// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// activeProjectStatuses are what ?status=active asks for: the statuses the
// active-project cap counts.
var activeProjectStatuses = []entity.ProjectStatus{
	entity.ProjectStatusBacklog, entity.ProjectStatusNotStarted, entity.ProjectStatusOngoing, entity.ProjectStatusBlocked,
}

// FromQueryToProjectStatusesEntity reads ?status=: a comma-separated list of
// statuses, or active (not archived, completed or rejected), all (all but
// archived, as none) or archived. nil and false for a name it does not know.
func FromQueryToProjectStatusesEntity(q string) ([]entity.ProjectStatus, bool) {
	var out []entity.ProjectStatus
	for _, name := range strings.Split(q, ",") {
		switch name = strings.TrimSpace(name); name {
		case "", "all":
		case "active":
			out = append(out, activeProjectStatuses...)
		default:
			s := entity.ParseProjectStatus(name)
			if s == entity.ProjectStatusUnknown {
				return nil, false
			}
			out = append(out, s)
		}
	}
	return out, true
}

// FromHTTPRequestToSearchProjectsRequestEntity reads a search of the team's
// projects: ?q=, ?status=, ?limit= and ?cursor=. nil when one is not valid.
func FromHTTPRequestToSearchProjectsRequestEntity(query func(string) string, userID, teamID int64) *entity.SearchProjectsRequest {
	rq := &entity.SearchProjectsRequest{UserID: userID, TeamID: teamID, Q: query("q")}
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
func FromProjectRequestViewToProjectFieldsEntity(v view.ProjectRequest) *entity.ProjectFields {
	f := &entity.ProjectFields{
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
func FromMilestoneRequestViewToMilestoneFieldsEntity(v view.MilestoneRequest) entity.MilestoneFields {
	return entity.MilestoneFields{Name: v.Name, Description: v.Description, TargetDate: v.TargetDate, SortOrder: v.SortOrder}
}

// FromProjectLinkRequestViewToAddProjectLinkRequestEntity is the link a
// request adds; nil when its docId is not an id.
func FromProjectLinkRequestViewToAddProjectLinkRequestEntity(v view.ProjectLinkRequest, ref entity.ProjectRef) *entity.AddProjectLinkRequest {
	rq := &entity.AddProjectLinkRequest{Ref: ref, URL: strings.TrimSpace(v.URL), Title: v.Title}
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
func FromProjectEntityToView(p entity.Project) view.Project {
	v := view.Project{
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
	v.Progress = view.ProjectProgress{Completed: p.Progress.Completed, Total: p.Progress.Total, Rejected: p.Progress.Rejected}
	v.Working = view.ProjectPeople{People: make([]view.TeamOwner, len(p.Working.People)), Total: p.Working.Total}
	for i, o := range p.Working.People {
		v.Working.People[i] = fromTeamOwner(o.UserID, o.Name, o.Picture)
	}
	return v
}

// FromProjectMilestoneEntityToView is a milestone as the API shows it.
func FromProjectMilestoneEntityToView(m entity.ProjectMilestone) view.ProjectMilestone {
	return view.ProjectMilestone{
		ID: id62(m.ID), ProjectID: id62(m.ProjectID), Name: m.Name, Description: m.Description, TargetDate: m.TargetDate,
		SortOrder: m.SortOrder, Version: m.Version, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// FromProjectLinkEntityToView is a link as the API shows it.
func FromProjectLinkEntityToView(l entity.ProjectLink) view.ProjectLink {
	return view.ProjectLink{
		ID: id62(l.ID), ProjectID: id62(l.ProjectID), Kind: l.Kind.String(), Provider: l.Provider.String(),
		URL: l.URL, DocID: idOrEmpty(l.DocID), Title: l.Title,
		AddedBy:       fromTeamOwner(l.AddedBy.UserID, l.AddedBy.Name, l.AddedBy.Picture),
		ByWorkspaceID: idOrEmpty(l.ByWorkspaceID), CreatedAt: l.CreatedAt,
	}
}

// FromProjectWorkspaceEntityToView is a project's workspace as the API
// shows it.
func FromProjectWorkspaceEntityToView(w entity.ProjectWorkspace) view.ProjectWorkspace {
	return view.ProjectWorkspace{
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
func FromProjectPageEntityToHTTPResponse(e entity.ProjectPage) []byte {
	out := view.SearchProjectsResponse{Projects: make([]view.Project, len(e.Projects)), NextCursor: idOrEmpty(e.NextCursor),
		Caps: view.ProjectTeamCaps{MaxProjects: e.Caps.MaxProjects, MaxActiveProjects: e.Caps.MaxActiveProjects,
			ProjectCount: e.Caps.ProjectCount, ActiveProjectCount: e.Caps.ActiveProjectCount}}
	for i, p := range e.Projects {
		out.Projects[i] = FromProjectEntityToView(p)
	}
	return marshal(out)
}

// FromProjectDetailEntityToHTTPResponse renders a project with its parts.
func FromProjectDetailEntityToHTTPResponse(e entity.ProjectDetail) []byte {
	out := view.ProjectResponse{
		Project: FromProjectEntityToView(e.Project), Milestones: make([]view.ProjectMilestone, len(e.Milestones)),
		Links: make([]view.ProjectLink, len(e.Links)), Workspaces: make([]view.ProjectWorkspace, len(e.Workspaces)),
		Caps: view.ProjectCaps{MaxMilestones: e.Caps.MaxMilestones, MaxLinks: e.Caps.MaxLinks, MaxWorkspaces: e.Caps.MaxWorkspaces,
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
func FromProjectEntityToHTTPResponse(p entity.Project) []byte {
	return marshal(FromProjectEntityToView(p))
}

// FromProjectMilestoneEntityToHTTPResponse renders a milestone.
func FromProjectMilestoneEntityToHTTPResponse(m entity.ProjectMilestone) []byte {
	return marshal(FromProjectMilestoneEntityToView(m))
}

// FromProjectLinkEntityToHTTPResponse renders a link.
func FromProjectLinkEntityToHTTPResponse(l entity.ProjectLink) []byte {
	return marshal(FromProjectLinkEntityToView(l))
}

// FromProjectWorkspaceEntityToHTTPResponse renders a project's workspace.
func FromProjectWorkspaceEntityToHTTPResponse(w entity.ProjectWorkspace) []byte {
	return marshal(FromProjectWorkspaceEntityToView(w))
}

// FromWorkspaceProjectEntitiesToHTTPResponse is a workspace's projects as
// its agent reads them.
func FromWorkspaceProjectEntitiesToHTTPResponse(ps []entity.WorkspaceProject) []byte {
	out := make([]view.WorkspaceProject, len(ps))
	for i, p := range ps {
		out[i] = view.WorkspaceProject{ID: id62(p.Project.ID), Name: p.Project.Name, TeamKey: p.TeamKey,
			Status: p.Project.Status.String(), Milestones: make([]view.WorkspaceProjectMilestone, len(p.Milestones))}
		for j, m := range p.Milestones {
			out[i].Milestones[j] = view.WorkspaceProjectMilestone{ID: id62(m.ID), Name: m.Name, TargetDate: string(m.TargetDate)}
		}
	}
	return marshal(out)
}
