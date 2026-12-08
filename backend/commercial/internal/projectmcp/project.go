// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmcp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	projectmapper "github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/teamtools"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The project tool: a team's projects, their milestones and links, run by
// the controller the pages use, so every rule, cap and limit holds here as
// there. There is no delete: a person deletes from the page.

type (
	SearchProjectsParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		Q      string `json:"q,omitempty" jsonschema:"Words of the project's name"`
		Status string `json:"status,omitempty" jsonschema:"Comma-separated: backlog, notstarted, ongoing, blocked, completed, rejected, or active for the first four. Archived projects are never listed"`
		Limit  int    `json:"limit,omitempty" jsonschema:"At most this many, 20 by default and 50 at most"`
		Cursor string `json:"cursor,omitempty" jsonschema:"nextCursor of the page before"`
	}
	GetProjectParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		teamtools.OneProject
	}
	CreateProjectParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		teamtools.NewProject
		teamtools.FirstProjectKey
	}
	UpdateProjectParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		teamtools.ProjectEdit
		Status *string `json:"status,omitempty" jsonschema:"backlog, notstarted, ongoing, blocked, archived, completed or rejected"`
		teamtools.ProjectPlanEdit
		SortOrder *float64 `json:"sortOrder,omitempty" jsonschema:"Its place among the team's projects"`
	}
	AddMilestoneParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		teamtools.NewMilestone
	}
	UpdateMilestoneParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		teamtools.MilestoneEdit
	}
	AddProjectLinkParams struct {
		TeamID    string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID string `json:"projectId" jsonschema:"The project's id"`
		URL       string `json:"url,omitempty" jsonschema:"An http or https URL, such as a pull request; send url or docId"`
		DocID     string `json:"docId,omitempty" jsonschema:"A Pano doc's id: one of the account's is shared with the team at the same time"`
		Title     string `json:"title,omitempty" jsonschema:"The link's title; worked out from the URL when left out"`
	}
	RemoveProjectLinkParams struct {
		TeamID    string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID string `json:"projectId" jsonschema:"The project's id"`
		LinkID    string `json:"linkId" jsonschema:"The link's id, from the project's get"`
	}
	ProjectToolParams struct {
		Action  string         `json:"action" jsonschema:"What to do: one of the actions this tool's description lists, or help for each action's fields and an example."`
		Payload map[string]any `json:"payload,omitempty" jsonschema:"The fields the chosen action works on, such as the ids it reads or the text it writes; help with payload {\"topic\": \"<action>\"} names them and gives an example. Leave it out for an action that takes none."`
	}
)

const projectToolDescription = "Plan a team's work: its projects, their milestones and links. A project belongs to a team the account is in, and every member, and this server, may change it; " +
	"its issues are in the issue tool. " + coremcp.TwoInputs +
	"Every action takes teamId when the account is in more than one team. " +
	"search (q, status, limit, cursor): the team's projects, with their progress; archived projects are never listed. " +
	"get (projectId): one project with its description, milestones, links and the workspaces working on it. " +
	"create (name, and optional summary, description, icon, color, status, priority, leadUserId, startDate, targetDate): at most 10 a minute; a team without an issue key needs issueKey and teamVersion first. " +
	"update (projectId, version): changes only the fields sent; a change since you read it is refused. " +
	"addMilestone (projectId, name), updateMilestone (projectId, milestoneId, version). " +
	"addLink (projectId, url or docId): a pull request, a page or a Pano doc; removeLink (projectId, linkId). " +
	"Projects and milestones are deleted only from the page."

func (s *supervisorTools) projectActions() []mcpevent.ToolAction {
	return []mcpevent.ToolAction{
		mcpevent.NewToolAction("search", "Find a team's projects, with their status, lead, dates and progress.", s.handleSearchProjects).
			WithDetails("Archived projects are never listed; get still reads one by its id. Rows leave the description out.").
			WithExample(`{"q": "launch", "status": "active"}`).
			ReadOnly(),
		mcpevent.NewToolAction("get", "Get a project with its description, milestones, links, workspaces and caps.", s.handleGetProject).
			WithExample(`{"projectId": "0nCjb0R908y"}`).
			ReadOnly(),
		mcpevent.NewToolAction("create", "Create a project in a team.", s.handleCreateProject).
			WithDetails("Limited to 10 a minute per account, as on the page. A team needs its issue key, 3 capital letters set once, before its first project: send issueKey and teamVersion when the refusal asks for them.").
			WithExample(`{"name": "Launch", "summary": "Ship the public beta", "status": "notstarted", "targetDate": "2027-02-01"}`),
		mcpevent.NewToolAction("update", "Update a project: only the fields sent change.", s.handleUpdateProject).
			WithDetails("Send the version you read; a change made since is refused with the version now, and you read it again.").
			WithExample(`{"projectId": "0nCjb0R908y", "version": 2, "status": "ongoing"}`),
		mcpevent.NewToolAction("addMilestone", "Add a milestone to a project.", s.handleAddMilestone).
			WithExample(`{"projectId": "0nCjb0R908y", "name": "Beta", "targetDate": "2027-01-20"}`),
		mcpevent.NewToolAction("updateMilestone", "Update a milestone: only the fields sent change.", s.handleUpdateMilestone).
			WithExample(`{"projectId": "0nCjb0R908y", "milestoneId": "0nCmX7TfquC", "version": 1, "name": "Beta 1"}`),
		mcpevent.NewToolAction("addLink", "Link a URL or a Pano doc to a project.", s.handleAddProjectLink).
			WithDetails("Send url or docId. One of the account's own Pano docs is shared with the team at the same time; someone else's must already be.").
			WithExample(`{"projectId": "0nCjb0R908y", "url": "https://github.com/o/r/pull/12"}`),
		mcpevent.NewToolAction("removeLink", "Remove a link from a project. A Pano doc stays shared.", s.handleRemoveProjectLink).
			WithExample(`{"projectId": "0nCjb0R908y", "linkId": "0nCwjwkkEqK"}`),
	}
}

// projectRef is the project a call names, in the team it works in.
func (s *supervisorTools) projectRef(ctx context.Context, teamID, projectID string) (projectentity.ProjectRef, error) {
	if s.projects == nil || s.teams == nil {
		return projectentity.ProjectRef{}, errNoTeamTools
	}
	userID := caller(ctx)
	ref := projectentity.ProjectRef{UserID: userID}
	if projectID != "" {
		if ref.ProjectID = monoflake.IDFromBase62(projectID).Int64(); ref.ProjectID <= 0 {
			return ref, fmt.Errorf("projectId %q is not an id", projectID)
		}
	}
	var err error
	ref.TeamID, err = s.teamID(ctx, userID, teamID)
	return ref, err
}

var errArchivedSearch = errors.New("search never lists archived projects: get one by its id")

func (s *supervisorTools) handleSearchProjects(ctx context.Context, req *mcp.CallToolRequest, args SearchProjectsParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "searchProjects", 0)
	ref, err := s.projectRef(ctx, args.TeamID, "")
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq := projectmapper.FromHTTPRequestToSearchProjectsRequestEntity(func(name string) string {
		return map[string]string{"q": args.Q, "status": args.Status, "limit": teamtools.LimitText(args.Limit), "cursor": args.Cursor}[name]
	}, ref.UserID, ref.TeamID)
	if rq == nil {
		return coremcp.ErrorResponse(errors.New("status names a status no project has, or cursor is not one a search answered")), nil, nil
	}
	if slices.Contains(rq.Statuses, projectentity.ProjectStatusArchived) {
		return coremcp.ErrorResponse(errArchivedSearch), nil, nil
	}
	page, err := s.projects.SearchProjects(ctx, *rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectPageEntityToHTTPResponse(page))), nil, nil
}

func (s *supervisorTools) handleGetProject(ctx context.Context, req *mcp.CallToolRequest, args GetProjectParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "getProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	d, err := s.projects.GetProject(ctx, ref)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *supervisorTools) handleCreateProject(ctx context.Context, req *mcp.CallToolRequest, args CreateProjectParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "createProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, "")
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	f := args.NewProject.Fields()
	if f == nil {
		return coremcp.ErrorResponse(teamtools.ErrLeadID), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	d, err := s.projects.CreateProject(sctx, projectentity.CreateProjectRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		Fields: *f, IssueKey: args.IssueKey, TeamVersion: args.TeamVersion})
	if err != nil {
		return coremcp.ErrorResponse(s.keyHint(ctx, ref.UserID, ref.TeamID, err)), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *supervisorTools) handleUpdateProject(ctx context.Context, req *mcp.CallToolRequest, args UpdateProjectParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "updateProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	f := teamtools.ProjectChanges(args.ProjectEdit, args.Status, args.ProjectPlanEdit, args.SortOrder)
	if f == nil {
		return coremcp.ErrorResponse(teamtools.ErrLeadID), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	p, err := s.projects.UpdateProject(sctx, projectentity.UpdateProjectRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		ProjectID: ref.ProjectID, Version: args.Version, Fields: *f})
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectEntityToHTTPResponse(p))), nil, nil
}

func (s *supervisorTools) handleAddMilestone(ctx context.Context, req *mcp.CallToolRequest, args AddMilestoneParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "addProjectMilestone", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	m, err := s.projects.CreateMilestone(sctx, ref, args.NewMilestone.Fields())
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectMilestoneEntityToHTTPResponse(m))), nil, nil
}

func (s *supervisorTools) handleUpdateMilestone(ctx context.Context, req *mcp.CallToolRequest, args UpdateMilestoneParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "updateProjectMilestone", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	if ref, err = args.MilestoneRef(ref); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	m, err := s.projects.UpdateMilestone(sctx, ref, args.MilestoneEdit.Fields())
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectMilestoneEntityToHTTPResponse(m))), nil, nil
}

func (s *supervisorTools) handleAddProjectLink(ctx context.Context, req *mcp.CallToolRequest, args AddProjectLinkParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "addProjectLink", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq := projectmapper.FromProjectLinkRequestViewToAddProjectLinkRequestEntity(projectview.ProjectLinkRequest{URL: args.URL, DocID: args.DocID, Title: args.Title}, ref)
	if rq == nil {
		return coremcp.ErrorResponse(fmt.Errorf("docId %q is not an id", args.DocID)), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	l, err := s.projects.AddLink(sctx, *rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromProjectLinkEntityToHTTPResponse(l))), nil, nil
}

func (s *supervisorTools) handleRemoveProjectLink(ctx context.Context, req *mcp.CallToolRequest, args RemoveProjectLinkParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "removeProjectLink", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	if ref.ID, err = teamtools.PartID("linkId", args.LinkID); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	if err := s.projects.RemoveLink(sctx, ref); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse("link removed"), nil, nil
}
