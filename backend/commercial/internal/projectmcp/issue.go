// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	projectmapper "github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/teamtools"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/handler/coremcp"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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
		TeamID string `json:"teamId,omitempty" jsonschema:"The team; needed only when the account is in more than one team and q is not an identifier"`
		teamtools.IssueFilter
	}
	GetIssueParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		teamtools.OneIssue
	}
	CreateIssueParams struct {
		TeamID    string `json:"teamId,omitempty" jsonschema:"The team; needed only when the account is in more than one team"`
		ProjectID string `json:"projectId" jsonschema:"The project it is in, which is not archived"`
		teamtools.NewIssue
	}
	UpdateIssueParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		teamtools.IssueEdit
		ProjectID *string `json:"projectId,omitempty" jsonschema:"Moves it, with its sub-issues, to another project of the team"`
		teamtools.IssuePlanEdit
		SortOrder *float64 `json:"sortOrder,omitempty" jsonschema:"Its place in its status's column"`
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
		TeamID string `json:"teamId,omitempty" jsonschema:"The team; needed only for an id when the account is in more than one team"`
		teamtools.IssueBlocker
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
	"once a task works on it, its status follows that task. " + coremcp.TwoInputs +
	"Every action takes teamId when the account is in more than one team, except with an identifier, whose key names the team. " +
	"search (q: title words or an identifier, projectId, milestoneId, status, priority, assignee, workedBy, parentId, blocked, limit, cursor): issues of projects that are not archived; blockedByOpen counts the open issues each is blocked by, and openBlockers names the first three. " +
	"get (issueId): one issue with its parent, sub-issues, the tasks that worked on it, blockedBy and blocks. " +
	"create (projectId, title, and optional description, status, priority, milestoneId, parentId for a sub-issue, assigneeUserId, dueDate): at most 10 a minute. " +
	"update (issueId, version): changes only the fields sent; status is refused while a task is open on it. " +
	"workOn (issueId, workspaceId): starts a task on it in one of the account's workspaces shared with the team, refused while another is open; the answer's openBlockers lists the open issues it is still blocked by. " +
	"addLink (issueId, url or docId) and removeLink (issueId, linkId): links its tasks' messages do not already bring; a removed link stays removed. " +
	"addBlocker and removeBlocker (issueId, blockerId): the issue is blocked by another of the team until that one is completed or rejected; one that would close a loop is refused, naming it. " +
	"history (issueId): what changed, and who did it. Issues are deleted only from the page."

func (s *supervisorTools) issueActions() []mcpevent.ToolAction {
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

// issuesReady refuses a call on a server without the issue controllers.
func (s *supervisorTools) issuesReady() error {
	if s.issues == nil || s.projects == nil || s.teams == nil {
		return errNoTeamTools
	}
	return nil
}

func (s *supervisorTools) handleSearchIssues(ctx context.Context, req *mcp.CallToolRequest, args SearchIssuesParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "searchIssues", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	userID := caller(ctx)
	var teamID int64
	var err error
	if ref := projectmapper.FromPathToIssueRefEntity(args.Q, userID, 0, true); args.TeamID == "" && ref != nil && ref.Key != "" {
		teamID, err = s.keyTeam(ctx, userID, ref.Key)
		if errors.Is(err, entity.ErrNotFound) {
			return coremcp.TextResponse(string(projectmapper.FromIssuePageEntityToHTTPResponse(projectentity.IssuePage{Issues: []projectentity.Issue{}}))), nil, nil
		}
	} else {
		teamID, err = s.teamID(ctx, userID, args.TeamID)
	}
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq := args.IssueFilter.Request(userID, teamID)
	if rq == nil {
		return coremcp.ErrorResponse(teamtools.ErrIssueFilter), nil, nil
	}
	// The repository leaves archived projects out unless the search names
	// one; here it never lists them.
	if rq.ProjectID != 0 {
		d, err := s.projects.GetProject(ctx, projectentity.ProjectRef{UserID: userID, TeamID: teamID, ProjectID: rq.ProjectID})
		if err != nil {
			return coremcp.ErrorResponse(err), nil, nil
		}
		if err := teamtools.Searchable(d.Project); err != nil {
			return coremcp.ErrorResponse(err), nil, nil
		}
	}
	page, err := s.issues.SearchIssues(ctx, *rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssuePageEntityToHTTPResponse(page))), nil, nil
}

func (s *supervisorTools) handleGetIssue(ctx context.Context, req *mcp.CallToolRequest, args GetIssueParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "getIssue", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref, err := s.issueRef(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	d, err := s.issues.GetIssue(ctx, ref)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *supervisorTools) handleCreateIssue(ctx context.Context, req *mcp.CallToolRequest, args CreateIssueParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "createIssue", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	userID := caller(ctx)
	teamID, err := s.teamID(ctx, userID, args.TeamID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	f := args.NewIssue.Fields(args.ProjectID)
	if f == nil {
		return coremcp.ErrorResponse(teamtools.ErrIssueIDs), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	d, err := s.issues.CreateIssue(sctx, projectentity.CreateIssueRequest{UserID: userID, TeamID: teamID, Fields: *f})
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}

func (s *supervisorTools) handleUpdateIssue(ctx context.Context, req *mcp.CallToolRequest, args UpdateIssueParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "updateIssue", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	f := teamtools.IssueChanges(args.IssueEdit, args.ProjectID, args.IssuePlanEdit, args.SortOrder)
	if f == nil {
		return coremcp.ErrorResponse(teamtools.ErrIssueIDs), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	i, err := s.issues.UpdateIssue(sctx, projectentity.UpdateIssueRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		IssueID: ref.IssueID, Version: args.Version, Fields: *f})
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueEntityToHTTPResponse(i))), nil, nil
}

func (s *supervisorTools) handleWorkOnIssue(ctx context.Context, req *mcp.CallToolRequest, args WorkOnIssueParams) (*mcp.CallToolResult, any, error) {
	workspaceID := monoflake.IDFromBase62(args.WorkspaceID).Int64()
	s.host.CountToolCall(ctx, "workOnIssue", max(workspaceID, 0))
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq := projectmapper.FromWorkOnIssueRequestViewToWorkOnIssueRequestEntity(projectview.WorkOnIssueRequest{WorkspaceID: args.WorkspaceID,
		Assignee: args.Assignee, AllowAllCommands: args.AllowAllCommands, ChosenAgent: args.ChosenAgent,
		ChosenModel: args.ChosenModel, ChosenEffort: args.ChosenEffort}, ref)
	if rq == nil {
		return coremcp.ErrorResponse(fmt.Errorf("workspaceId %q is not an id: take one from workspace list", args.WorkspaceID)), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq.BySupervisor = true
	res, err := s.issues.WorkOnIssue(sctx, *rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromWorkOnIssueResponseEntityToHTTPResponse(res, ref.TeamID))), nil, nil
}

func (s *supervisorTools) handleIssueHistory(ctx context.Context, req *mcp.CallToolRequest, args IssueHistoryParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "issueHistory", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref.Limit = args.Limit
	if args.Cursor != "" {
		if ref.Cursor, err = teamtools.PartID("cursor", args.Cursor); err != nil {
			return coremcp.ErrorResponse(err), nil, nil
		}
	}
	page, err := s.issues.ListHistory(ctx, ref)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueActivityPageEntityToHTTPResponse(page))), nil, nil
}

func (s *supervisorTools) handleAddIssueLink(ctx context.Context, req *mcp.CallToolRequest, args AddIssueLinkParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "addIssueLink", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq := projectmapper.FromIssueLinkRequestViewToAddIssueLinkRequestEntity(projectview.IssueLinkRequest{URL: args.URL, DocID: args.DocID, Title: args.Title}, ref)
	if rq == nil {
		return coremcp.ErrorResponse(fmt.Errorf("docId %q is not an id", args.DocID)), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	l, err := s.issues.AddLink(sctx, *rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueLinkEntityToHTTPResponse(l))), nil, nil
}

func (s *supervisorTools) handleRemoveIssueLink(ctx context.Context, req *mcp.CallToolRequest, args RemoveIssueLinkParams) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, "removeIssueLink", 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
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
	if err := s.issues.RemoveLink(sctx, ref); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse("link removed"), nil, nil
}

// issueBlocker reads an edge's two issues: the one that waits, as writes
// take it, and its blocker by id or identifier.
func (s *supervisorTools) issueBlocker(ctx context.Context, args IssueBlockerParams) (projectentity.IssueBlockerRequest, error) {
	ref, err := s.issueID(ctx, caller(ctx), args.TeamID, args.IssueID)
	if err != nil {
		return projectentity.IssueBlockerRequest{}, err
	}
	return args.IssueBlocker.Request(ref)
}

func (s *supervisorTools) handleAddIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams) (*mcp.CallToolResult, any, error) {
	return s.changeIssueBlocker(ctx, req, args, "addIssueBlocker", func(c context.Context, rq projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error) {
		return s.issues.AddBlocker(c, rq)
	})
}

func (s *supervisorTools) handleRemoveIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams) (*mcp.CallToolResult, any, error) {
	return s.changeIssueBlocker(ctx, req, args, "removeIssueBlocker", func(c context.Context, rq projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error) {
		return s.issues.RemoveBlocker(c, rq)
	})
}

// changeIssueBlocker runs an edge change as the supervisor, and answers the
// issue that waits as it is now.
func (s *supervisorTools) changeIssueBlocker(ctx context.Context, req *mcp.CallToolRequest, args IssueBlockerParams, name string,
	change func(context.Context, projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error)) (*mcp.CallToolResult, any, error) {
	s.host.CountToolCall(ctx, name, 0)
	if err := s.issuesReady(); err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	rq, err := s.issueBlocker(ctx, args)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	sctx, err := s.host.AsSupervisor(ctx, req)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	d, err := change(sctx, rq)
	if err != nil {
		return coremcp.ErrorResponse(err), nil, nil
	}
	return coremcp.TextResponse(string(projectmapper.FromIssueDetailEntityToHTTPResponse(d))), nil, nil
}
