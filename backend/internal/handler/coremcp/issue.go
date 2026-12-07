// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/mustafaturan/monoflake"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The issue tool: a team's issues, run by the controller the pages use. An
// issue is named by its id or its identifier (ENG-42), which is looked up in
// the account's teams. workOn starts a task on it in one of the person's
// workspaces, as the page's "Work on it in my workspace" does; from then on
// the issue follows that task. There is no delete and no linking of a task
// that did not start from the issue.

type (
	SearchIssuesParams struct {
		TeamID      string `json:"teamId,omitempty" jsonschema:"The team; needed only when the account is in more than one team and q is not an identifier"`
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
	GetIssueParams struct {
		TeamID  string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
	}
	CreateIssueParams struct {
		TeamID         string  `json:"teamId,omitempty" jsonschema:"The team; needed only when the account is in more than one team"`
		ProjectID      string  `json:"projectId" jsonschema:"The project it is in, which is not archived"`
		Title          string  `json:"title" jsonschema:"The issue's title"`
		Description    *string `json:"description,omitempty" jsonschema:"Markdown"`
		Status         *string `json:"status,omitempty" jsonschema:"backlog (the default), notstarted, ongoing, blocked, completed or rejected"`
		Priority       *string `json:"priority,omitempty" jsonschema:"none (the default), urgent, high, medium or low"`
		MilestoneID    *string `json:"milestoneId,omitempty" jsonschema:"One of the project's milestones"`
		ParentID       *string `json:"parentId,omitempty" jsonschema:"A top-level issue of the same project, making this one its sub-issue"`
		AssigneeUserID *string `json:"assigneeUserId,omitempty" jsonschema:"A team member's user id"`
		DueDate        *string `json:"dueDate,omitempty" jsonschema:"A day: 2027-01-15"`
	}
	UpdateIssueParams struct {
		TeamID         string   `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID        string   `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		Version        int64    `json:"version" jsonschema:"The version you read: a change made since is refused, and you read it again"`
		Title          *string  `json:"title,omitempty" jsonschema:"The issue's title"`
		Description    *string  `json:"description,omitempty" jsonschema:"Markdown"`
		Status         *string  `json:"status,omitempty" jsonschema:"backlog, notstarted, ongoing, blocked, completed or rejected; refused while a task is open on it, since it follows that task"`
		Priority       *string  `json:"priority,omitempty" jsonschema:"none, urgent, high, medium or low"`
		ProjectID      *string  `json:"projectId,omitempty" jsonschema:"Moves it, with its sub-issues, to another project of the team"`
		MilestoneID    *string  `json:"milestoneId,omitempty" jsonschema:"One of its project's milestones; empty clears it"`
		ParentID       *string  `json:"parentId,omitempty" jsonschema:"A top-level issue of the same project; empty makes it top level"`
		AssigneeUserID *string  `json:"assigneeUserId,omitempty" jsonschema:"A team member's user id; empty clears it"`
		DueDate        *string  `json:"dueDate,omitempty" jsonschema:"A day: 2027-01-15; empty clears it"`
		SortOrder      *float64 `json:"sortOrder,omitempty" jsonschema:"Its place in its status's column"`
	}
	WorkOnIssueParams struct {
		TeamID           string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID          string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		WorkspaceID      string `json:"workspaceId" jsonschema:"One of the account's workspaces, shared with the team with its tasks visible; put on the project if it is not yet"`
		Assignee         string `json:"assignee,omitempty" jsonschema:"enum: agent, human. Defaults to agent"`
		AllowAllCommands bool   `json:"allowAllCommands,omitempty" jsonschema:"Let the task run commands without asking for permission"`
		ChosenAgent      string `json:"chosenAgent,omitempty" jsonschema:"The agent to run it, as the workspace's task form names it"`
		ChosenModel      string `json:"chosenModel,omitempty" jsonschema:"The model to run it with"`
		ChosenEffort     string `json:"chosenEffort,omitempty" jsonschema:"The reasoning level to run it at"`
	}
	AddIssueLinkParams struct {
		TeamID  string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		URL     string `json:"url,omitempty" jsonschema:"An http or https URL, such as a pull request; send url or docId"`
		DocID   string `json:"docId,omitempty" jsonschema:"A Pano doc's id: one of the account's is shared with the team at the same time"`
		Title   string `json:"title,omitempty" jsonschema:"The link's title; worked out from the URL when left out"`
	}
	RemoveIssueLinkParams struct {
		TeamID  string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		LinkID  string `json:"linkId" jsonschema:"The link's id, from the issue's get"`
	}
	IssueBlockerParams struct {
		TeamID    string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID   string `json:"issueId" jsonschema:"The issue that waits: its id, or its identifier like ENG-42"`
		BlockerID string `json:"blockerId" jsonschema:"The issue it waits on, of the same team: its id, or its identifier like ENG-3"`
	}
	IssueHistoryParams struct {
		TeamID  string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		IssueID string `json:"issueId" jsonschema:"The issue's id, or its identifier like ENG-42"`
		Limit   int    `json:"limit,omitempty" jsonschema:"At most this many, 20 by default and 50 at most"`
		Cursor  string `json:"cursor,omitempty" jsonschema:"nextCursor of the page before"`
	}
	IssueToolParams struct {
		Action  string         `json:"action" jsonschema:"What to do: one of the actions this tool's description lists, or help for each action's fields and an example."`
		Payload map[string]any `json:"payload,omitempty" jsonschema:"The fields the chosen action works on, such as the ids it reads or the text it writes; help with payload {\"topic\": \"<action>\"} names them and gives an example. Leave it out for an action that takes none."`
	}
)

const issueToolDescription = "File, find and dispatch a team's issues. An issue is in a project (see the project tool) and is named by its id or its identifier, like ENG-42; " +
	"once a task works on it, its status follows that task. " + twoInputs +
	"Every action takes teamId when the account is in more than one team, except with an identifier, whose key names the team. " +
	"search (q: title words or an identifier, projectId, milestoneId, status, priority, assignee, workedBy, parentId, blocked, limit, cursor): issues of projects that are not archived; blockedByOpen counts the open issues each is blocked by, and openBlockers names the first three. " +
	"get (issueId): one issue with its parent, sub-issues, the tasks that worked on it, blockedBy and blocks. " +
	"create (projectId, title, and optional description, status, priority, milestoneId, parentId for a sub-issue, assigneeUserId, dueDate): at most 10 a minute. " +
	"update (issueId, version): changes only the fields sent; status is refused while a task is open on it. " +
	"workOn (issueId, workspaceId): starts a task on it in one of the account's workspaces shared with the team, refused while another is open; the answer's openBlockers lists the open issues it is still blocked by. " +
	"addLink (issueId, url or docId) and removeLink (issueId, linkId): links its tasks' messages do not already bring; a removed link stays removed. " +
	"addBlocker and removeBlocker (issueId, blockerId): the issue is blocked by another of the team until that one is completed or rejected; one that would close a loop is refused, naming it. " +
	"history (issueId): what changed, and who did it. Issues are deleted only from the page."

func (s *WorkspaceServer) issueActions() []mcpevent.ToolAction {
	return []mcpevent.ToolAction{
		mcpevent.NewToolAction("search", "Find a team's issues by title words or identifier, and filters.", s.handleSearchIssues).
			WithDetails("Issues of archived projects are never listed; get still reads one. Rows leave the description out. blockedByOpen counts the open issues (backlog, notstarted, ongoing or blocked) each is blocked by, and openBlockers gives the identifiers of the first three by number; blocked: true keeps only those with one, false those with none.").
			WithExample(`{"q": "login", "status": "backlog,notstarted", "assignee": "unassigned"}`).
			ReadOnly(),
		mcpevent.NewToolAction("get", "Get an issue with its parent, sub-issues and the tasks that worked on it.", s.handleGetIssue).
			WithExample(`{"issueId": "ENG-42"}`).
			ReadOnly(),
		mcpevent.NewToolAction("create", "File an issue in a project; with parentId, a sub-issue.", s.handleCreateIssue).
			WithDetails("Limited to 10 a minute per account, as on the page. Sub-issues are one level deep, in their parent's project.").
			WithExample(`{"projectId": "0nCjb0R908y", "title": "Fix the login redirect", "priority": "high", "parentId": "0nDT2iTEWWq"}`),
		mcpevent.NewToolAction("update", "Update an issue: only the fields sent change.", s.handleUpdateIssue).
			WithDetails("Send the version you read; it is also refused when its sub-issues changed meanwhile: read it again and retry. The assignee is a team member. The status is set by hand only while no task is open on the issue; while one is, it follows that task.").
			WithExample(`{"issueId": "ENG-42", "version": 3, "assigneeUserId": "0ZzhYQG2qtl"}`),
		mcpevent.NewToolAction("workOn", "Start a task on an issue in one of the account's workspaces.", s.handleWorkOnIssue).
			WithDetails("As the page's Work on it in my workspace: the workspace is shared with the team with its tasks visible, and is put on the project if it is not yet. The task carries the issue's identifier, title, description and link; the issue gets the person as its assignee if it has none, and follows the task from then on. Refused while another task is open on the issue, or when the issue moved to another project meanwhile: get it again and retry. An issue still blocked by open issues starts all the same: openBlockers in the answer names them, and you decide whether the work can go on.").
			WithExample(`{"issueId": "ENG-42", "workspaceId": "0ZzhYQG2qtl"}`),
		mcpevent.NewToolAction("addLink", "Link a URL or a Pano doc to an issue.", s.handleAddIssueLink).
			WithDetails("Links in its tasks' messages are copied onto it without a call. Send url or docId; one of the account's own Pano docs is shared with the team at the same time.").
			WithExample(`{"issueId": "ENG-42", "url": "https://github.com/o/r/pull/12"}`),
		mcpevent.NewToolAction("removeLink", "Remove a link from an issue; a later mention of it does not bring it back.", s.handleRemoveIssueLink).
			WithExample(`{"issueId": "ENG-42", "linkId": "0nCwjwkkEqK"}`),
		mcpevent.NewToolAction("addBlocker", "Mark an issue blocked by another issue of the same team.", s.handleAddIssueBlocker).
			WithDetails("The issue waits on blockerId until that one is completed or rejected; its own status does not change. Refused when it is already blocked by it, for the issue itself, for another team's issue, at the cap of blockers, and when blockerId already waits on the issue, directly or through others: the refusal names that chain.").
			WithExample(`{"issueId": "ENG-42", "blockerId": "ENG-3"}`),
		mcpevent.NewToolAction("removeBlocker", "Stop an issue being blocked by another.", s.handleRemoveIssueBlocker).
			WithExample(`{"issueId": "ENG-42", "blockerId": "ENG-3"}`),
		mcpevent.NewToolAction("history", "Read an issue's history, oldest first: who changed what, with which agent.", s.handleIssueHistory).
			WithExample(`{"issueId": "ENG-42"}`).
			ReadOnly(),
	}
}

func (s *WorkspaceServer) handleIssueTool(ctx context.Context, req *mcp.CallToolRequest, p IssueToolParams) (*mcp.CallToolResult, any, error) {
	return s.runTool(ctx, req, "issue", s.issueActions(), p.Action, p.Payload)
}

// issuesReady refuses a call on a server without the issue controllers.
func (s *WorkspaceServer) issuesReady() error {
	if s.issues == nil || s.projects == nil || s.teams == nil {
		return errNoTeamTools
	}
	return nil
}

var errIssueIDs = errors.New("projectId, milestoneId, parentId and assigneeUserId are ids, or empty to clear one")

func (s *WorkspaceServer) handleSearchIssues(ctx context.Context, req *mcp.CallToolRequest, args SearchIssuesParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "searchIssues", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	userID := caller(ctx)
	var teamID int64
	var err error
	if ref := apiMapper.FromPathToIssueRefEntity(args.Q, userID, 0, true); args.TeamID == "" && ref != nil && ref.Key != "" {
		teamID, err = s.keyTeam(ctx, userID, ref.Key)
		if errors.Is(err, entity.ErrNotFound) {
			return textResponse(string(apiMapper.FromIssuePageEntityToHTTPResponse(entity.IssuePage{Issues: []entity.Issue{}}))), nil, nil
		}
	} else {
		teamID, err = s.teamID(ctx, userID, args.TeamID)
	}
	if err != nil {
		return errorResponse(err), nil, nil
	}
	query := map[string]string{"q": args.Q, "project": args.ProjectID, "milestone": args.MilestoneID, "status": args.Status,
		"priority": args.Priority, "assignee": args.Assignee, "workedBy": args.WorkedBy, "parent": args.ParentID, "blocked": boolQuery(args.Blocked),
		"limit": limitText(args.Limit), "cursor": args.Cursor}
	rq := apiMapper.FromHTTPRequestToSearchIssuesRequestEntity(func(name string) string { return query[name] }, userID, teamID)
	if rq == nil {
		return errorResponse(errors.New("a filter is not valid: ids are ids, status and priority name theirs, assignee is me, unassigned or a member, workedBy me or a member, parentId an issue or none, blocked true or false")), nil, nil
	}
	// The repository leaves archived projects out unless the search names
	// one; here it never lists them.
	if rq.ProjectID != 0 {
		d, err := s.projects.GetProject(ctx, entity.ProjectRef{UserID: userID, TeamID: teamID, ProjectID: rq.ProjectID})
		if err != nil {
			return errorResponse(err), nil, nil
		}
		if d.Project.Status == entity.ProjectStatusArchived {
			return errorResponse(errors.New("search never lists the issues of an archived project: get one by its id or identifier")), nil, nil
		}
	}
	page, err := s.issues.SearchIssues(ctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssuePageEntityToHTTPResponse(page))), nil, nil
}

func (s *WorkspaceServer) handleGetIssue(ctx context.Context, req *mcp.CallToolRequest, args GetIssueParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getIssue", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	ref, err := s.issueRef(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	d, err := s.issues.GetIssue(ctx, ref)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *WorkspaceServer) handleCreateIssue(ctx context.Context, req *mcp.CallToolRequest, args CreateIssueParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createIssue", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	userID := caller(ctx)
	teamID, err := s.teamID(ctx, userID, args.TeamID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	f := apiMapper.FromIssueRequestViewToIssueFieldsEntity(view.IssueRequest{Title: &args.Title, Description: args.Description,
		Status: args.Status, Priority: args.Priority, ProjectID: &args.ProjectID, MilestoneID: args.MilestoneID, ParentID: args.ParentID,
		AssigneeUserID: args.AssigneeUserID, DueDate: args.DueDate})
	if f == nil {
		return errorResponse(errIssueIDs), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	d, err := s.issues.CreateIssue(sctx, entity.CreateIssueRequest{UserID: userID, TeamID: teamID, Fields: *f})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *WorkspaceServer) handleUpdateIssue(ctx context.Context, req *mcp.CallToolRequest, args UpdateIssueParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateIssue", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	f := apiMapper.FromIssueRequestViewToIssueFieldsEntity(view.IssueRequest{Title: args.Title, Description: args.Description,
		Status: args.Status, Priority: args.Priority, ProjectID: args.ProjectID, MilestoneID: args.MilestoneID, ParentID: args.ParentID,
		AssigneeUserID: args.AssigneeUserID, DueDate: args.DueDate, SortOrder: args.SortOrder})
	if f == nil {
		return errorResponse(errIssueIDs), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	i, err := s.issues.UpdateIssue(sctx, entity.UpdateIssueRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		IssueID: ref.IssueID, Version: args.Version, Fields: *f})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueEntityToHTTPResponse(i))), nil, nil
}

func (s *WorkspaceServer) handleWorkOnIssue(ctx context.Context, req *mcp.CallToolRequest, args WorkOnIssueParams) (*mcp.CallToolResult, any, error) {
	workspaceID := monoflake.IDFromBase62(args.WorkspaceID).Int64()
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "workOnIssue", max(workspaceID, 0))
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	rq := apiMapper.FromWorkOnIssueRequestViewToWorkOnIssueRequestEntity(view.WorkOnIssueRequest{WorkspaceID: args.WorkspaceID,
		Assignee: args.Assignee, AllowAllCommands: args.AllowAllCommands, ChosenAgent: args.ChosenAgent,
		ChosenModel: args.ChosenModel, ChosenEffort: args.ChosenEffort}, ref)
	if rq == nil {
		return errorResponse(fmt.Errorf("workspaceId %q is not an id: take one from workspace list", args.WorkspaceID)), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	rq.BySupervisor = true
	res, err := s.issues.WorkOnIssue(sctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromWorkOnIssueResponseEntityToHTTPResponse(res, ref.TeamID))), nil, nil
}

func (s *WorkspaceServer) handleIssueHistory(ctx context.Context, req *mcp.CallToolRequest, args IssueHistoryParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "issueHistory", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	ref.Limit = args.Limit
	if args.Cursor != "" {
		if ref.Cursor, err = partID("cursor", args.Cursor); err != nil {
			return errorResponse(err), nil, nil
		}
	}
	page, err := s.issues.ListHistory(ctx, ref)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueActivityPageEntityToHTTPResponse(page))), nil, nil
}

func (s *WorkspaceServer) handleAddIssueLink(ctx context.Context, req *mcp.CallToolRequest, args AddIssueLinkParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "addIssueLink", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	rq := apiMapper.FromIssueLinkRequestViewToAddIssueLinkRequestEntity(view.IssueLinkRequest{URL: args.URL, DocID: args.DocID, Title: args.Title}, ref)
	if rq == nil {
		return errorResponse(fmt.Errorf("docId %q is not an id", args.DocID)), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	l, err := s.issues.AddLink(sctx, *rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueLinkEntityToHTTPResponse(l))), nil, nil
}

func (s *WorkspaceServer) handleRemoveIssueLink(ctx context.Context, req *mcp.CallToolRequest, args RemoveIssueLinkParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "removeIssueLink", 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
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
	if err := s.issues.RemoveLink(sctx, ref); err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse("link removed"), nil, nil
}

// issueBlocker reads an edge's two issues: the one that waits, as writes
// take it, and its blocker by id or identifier.
func (s *WorkspaceServer) issueBlocker(ctx context.Context, args IssueBlockerParams) (entity.IssueBlockerRequest, error) {
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return entity.IssueBlockerRequest{}, err
	}
	rq := apiMapper.FromIssueBlockerRequestViewToIssueBlockerRequestEntity(view.IssueBlockerRequest{BlockerID: args.BlockerID}, ref)
	if rq == nil {
		return entity.IssueBlockerRequest{}, fmt.Errorf("blockerId %q is neither an id nor an identifier like ENG-3", args.BlockerID)
	}
	return *rq, nil
}

func (s *WorkspaceServer) handleAddIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams) (*mcp.CallToolResult, any, error) {
	return s.changeIssueBlocker(ctx, req, args, "addIssueBlocker", func(c context.Context, rq entity.IssueBlockerRequest) (entity.IssueDetail, error) {
		return s.issues.AddBlocker(c, rq)
	})
}

func (s *WorkspaceServer) handleRemoveIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams) (*mcp.CallToolResult, any, error) {
	return s.changeIssueBlocker(ctx, req, args, "removeIssueBlocker", func(c context.Context, rq entity.IssueBlockerRequest) (entity.IssueDetail, error) {
		return s.issues.RemoveBlocker(c, rq)
	})
}

// changeIssueBlocker runs an edge change as the supervisor, and answers the
// issue that waits as it is now.
func (s *WorkspaceServer) changeIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams, name string,
	change func(context.Context, entity.IssueBlockerRequest) (entity.IssueDetail, error)) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, name, 0)
	if err := s.issuesReady(); err != nil {
		return errorResponse(err), nil, nil
	}
	rq, err := s.issueBlocker(ctx, args)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	sctx, err := s.asSupervisor(ctx, req)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	d, err := change(sctx, rq)
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}

// boolQuery is an optional flag as a search's query names it: "" when it
// is not sent.
func boolQuery(b *bool) string {
	if b == nil {
		return ""
	}
	return strconv.FormatBool(*b)
}
