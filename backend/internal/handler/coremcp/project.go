// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mustafaturan/monoflake"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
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
		TeamID    string `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID string `json:"projectId" jsonschema:"The project's id"`
	}
	CreateProjectParams struct {
		TeamID      string  `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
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
		IssueKey    string  `json:"issueKey,omitempty" jsonschema:"Only while the team has no key yet: 3 capital letters, set once for good, which the team's issue identifiers start with"`
		TeamVersion int64   `json:"teamVersion,omitempty" jsonschema:"With issueKey: the team's version, from the refusal that asks for the key"`
	}
	UpdateProjectParams struct {
		TeamID      string   `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID   string   `json:"projectId" jsonschema:"The project's id"`
		Version     int64    `json:"version" jsonschema:"The version you read: a change made since is refused, and you read it again"`
		Name        *string  `json:"name,omitempty" jsonschema:"The project's name"`
		Summary     *string  `json:"summary,omitempty" jsonschema:"One line saying what it is for"`
		Description *string  `json:"description,omitempty" jsonschema:"Markdown"`
		Icon        *string  `json:"icon,omitempty" jsonschema:"One emoji"`
		Color       *string  `json:"color,omitempty" jsonschema:"gray, blue, purple, pink, red or sky"`
		Status      *string  `json:"status,omitempty" jsonschema:"backlog, notstarted, ongoing, blocked, archived, completed or rejected"`
		Priority    *string  `json:"priority,omitempty" jsonschema:"none, urgent, high, medium or low"`
		LeadUserID  *string  `json:"leadUserId,omitempty" jsonschema:"A team member's user id; empty clears the lead"`
		StartDate   *string  `json:"startDate,omitempty" jsonschema:"A day: 2027-01-15; empty clears it"`
		TargetDate  *string  `json:"targetDate,omitempty" jsonschema:"A day: 2027-02-01; empty clears it"`
		SortOrder   *float64 `json:"sortOrder,omitempty" jsonschema:"Its place among the team's projects"`
	}
	AddMilestoneParams struct {
		TeamID      string  `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID   string  `json:"projectId" jsonschema:"The project's id"`
		Name        string  `json:"name" jsonschema:"The milestone's name"`
		Description *string `json:"description,omitempty" jsonschema:"What it delivers"`
		TargetDate  *string `json:"targetDate,omitempty" jsonschema:"A day: 2027-01-20"`
	}
	UpdateMilestoneParams struct {
		TeamID      string   `json:"teamId,omitempty" jsonschema:"The team, from search results or the Teams page; needed only when the account is in more than one team"`
		ProjectID   string   `json:"projectId" jsonschema:"The project's id"`
		MilestoneID string   `json:"milestoneId" jsonschema:"The milestone's id, from the project's get"`
		Version     int64    `json:"version" jsonschema:"The milestone's version you read"`
		Name        *string  `json:"name,omitempty" jsonschema:"The milestone's name"`
		Description *string  `json:"description,omitempty" jsonschema:"What it delivers"`
		TargetDate  *string  `json:"targetDate,omitempty" jsonschema:"A day: 2027-01-20; empty clears it"`
		SortOrder   *float64 `json:"sortOrder,omitempty" jsonschema:"Its place among the project's milestones"`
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
	"its issues are in the issue tool. " + twoInputs +
	"Every action takes teamId when the account is in more than one team. " +
	"search (q, status, limit, cursor): the team's projects, with their progress; archived projects are never listed. " +
	"get (projectId): one project with its description, milestones, links and the workspaces working on it. " +
	"create (name, and optional summary, description, icon, color, status, priority, leadUserId, startDate, targetDate): at most 10 a minute; a team without an issue key needs issueKey and teamVersion first. " +
	"update (projectId, version): changes only the fields sent; a change since you read it is refused. " +
	"addMilestone (projectId, name), updateMilestone (projectId, milestoneId, version). " +
	"addLink (projectId, url or docId): a pull request, a page or a Pano doc; removeLink (projectId, linkId). " +
	"Projects and milestones are deleted only from the page."

func (s *WorkspaceServer) projectActions() []mcpevent.ToolAction {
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

func (s *WorkspaceServer) handleProjectTool(ctx context.Context, req *mcp.CallToolRequest, p ProjectToolParams) (*mcp.CallToolResult, any, error) {
	return s.runTool(ctx, req, "project", s.projectActions(), p.Action, p.Payload)
}

// projectRef is the project a call names, in the team it works in.
func (s *WorkspaceServer) projectRef(ctx context.Context, teamID, projectID string) (entity.ProjectRef, error) {
	if s.projects == nil || s.teams == nil {
		return entity.ProjectRef{}, errNoTeamTools
	}
	userID := caller(ctx)
	ref := entity.ProjectRef{UserID: userID}
	if projectID != "" {
		if ref.ProjectID = monoflake.IDFromBase62(projectID).Int64(); ref.ProjectID <= 0 {
			return ref, fmt.Errorf("projectId %q is not an id", projectID)
		}
	}
	var err error
	ref.TeamID, err = s.teamID(ctx, userID, teamID)
	return ref, err
}

// partID reads the id of a project's part: a milestone or a link.
func partID(field, id string) (int64, error) {
	n := monoflake.IDFromBase62(id).Int64()
	if n <= 0 {
		return 0, fmt.Errorf("%s %q is not an id", field, id)
	}
	return n, nil
}

var errArchivedSearch = errors.New("search never lists archived projects: get one by its id")

func (s *WorkspaceServer) handleSearchProjects(ctx context.Context, req *mcp.CallToolRequest, args SearchProjectsParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "searchProjects", 0)
	ref, err := s.projectRef(ctx, args.TeamID, "")
	if err != nil {
		return errorResponse(err), nil, nil
	}
	rq := apiMapper.FromHTTPRequestToSearchProjectsRequestEntity(func(name string) string {
		return map[string]string{"q": args.Q, "status": args.Status, "limit": limitText(args.Limit), "cursor": args.Cursor}[name]
	}, ref.UserID, ref.TeamID)
	if rq == nil {
		return errorResponse(errors.New("status names a status no project has, or cursor is not one a search answered")), nil, nil
	}
	if slices.Contains(rq.Statuses, entity.ProjectStatusArchived) {
		return errorResponse(errArchivedSearch), nil, nil
	}
	page, err := s.projects.SearchProjects(ctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectPageEntityToHTTPResponse(page))), nil, nil
}

// limitText is a page size as a query gives it: empty for the default.
func limitText(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func (s *WorkspaceServer) handleGetProject(ctx context.Context, req *mcp.CallToolRequest, args GetProjectParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	d, err := s.projects.GetProject(ctx, ref)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *WorkspaceServer) handleCreateProject(ctx context.Context, req *mcp.CallToolRequest, args CreateProjectParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, "")
	if err != nil {
		return errorResponse(err), nil, nil
	}
	f := apiMapper.FromProjectRequestViewToProjectFieldsEntity(view.ProjectRequest{Name: &args.Name, Summary: args.Summary,
		Description: args.Description, Icon: args.Icon, Color: args.Color, Status: args.Status, Priority: args.Priority,
		LeadUserID: args.LeadUserID, StartDate: args.StartDate, TargetDate: args.TargetDate})
	if f == nil {
		return errorResponse(errLeadID), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	d, err := s.projects.CreateProject(sctx, entity.CreateProjectRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		Fields: *f, IssueKey: args.IssueKey, TeamVersion: args.TeamVersion})
	if err != nil {
		return errorResponse(s.keyHint(ctx, ref.UserID, ref.TeamID, err)), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectDetailEntityToHTTPResponse(d))), nil, nil
}

var errLeadID = errors.New("leadUserId is not a user id")

func (s *WorkspaceServer) handleUpdateProject(ctx context.Context, req *mcp.CallToolRequest, args UpdateProjectParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateProject", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	f := apiMapper.FromProjectRequestViewToProjectFieldsEntity(view.ProjectRequest{Name: args.Name, Summary: args.Summary,
		Description: args.Description, Icon: args.Icon, Color: args.Color, Status: args.Status, Priority: args.Priority,
		LeadUserID: args.LeadUserID, StartDate: args.StartDate, TargetDate: args.TargetDate, SortOrder: args.SortOrder})
	if f == nil {
		return errorResponse(errLeadID), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	p, err := s.projects.UpdateProject(sctx, entity.UpdateProjectRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		ProjectID: ref.ProjectID, Version: args.Version, Fields: *f})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectEntityToHTTPResponse(p))), nil, nil
}

func (s *WorkspaceServer) handleAddMilestone(ctx context.Context, req *mcp.CallToolRequest, args AddMilestoneParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "addProjectMilestone", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	m, err := s.projects.CreateMilestone(sctx, ref, apiMapper.FromMilestoneRequestViewToMilestoneFieldsEntity(
		view.MilestoneRequest{Name: &args.Name, Description: args.Description, TargetDate: args.TargetDate}))
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectMilestoneEntityToHTTPResponse(m))), nil, nil
}

func (s *WorkspaceServer) handleUpdateMilestone(ctx context.Context, req *mcp.CallToolRequest, args UpdateMilestoneParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateProjectMilestone", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if ref.ID, err = partID("milestoneId", args.MilestoneID); err != nil {
		return errorResponse(err), nil, nil
	}
	ref.Version = args.Version
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	m, err := s.projects.UpdateMilestone(sctx, ref, apiMapper.FromMilestoneRequestViewToMilestoneFieldsEntity(
		view.MilestoneRequest{Name: args.Name, Description: args.Description, TargetDate: args.TargetDate, SortOrder: args.SortOrder}))
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectMilestoneEntityToHTTPResponse(m))), nil, nil
}

func (s *WorkspaceServer) handleAddProjectLink(ctx context.Context, req *mcp.CallToolRequest, args AddProjectLinkParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "addProjectLink", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	rq := apiMapper.FromProjectLinkRequestViewToAddProjectLinkRequestEntity(view.ProjectLinkRequest{URL: args.URL, DocID: args.DocID, Title: args.Title}, ref)
	if rq == nil {
		return errorResponse(fmt.Errorf("docId %q is not an id", args.DocID)), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	l, err := s.projects.AddLink(sctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromProjectLinkEntityToHTTPResponse(l))), nil, nil
}

func (s *WorkspaceServer) handleRemoveProjectLink(ctx context.Context, req *mcp.CallToolRequest, args RemoveProjectLinkParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "removeProjectLink", 0)
	ref, err := s.projectRef(ctx, args.TeamID, args.ProjectID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if ref.ID, err = partID("linkId", args.LinkID); err != nil {
		return errorResponse(err), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	if err := s.projects.RemoveLink(sctx, ref); err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse("link removed"), nil, nil
}
