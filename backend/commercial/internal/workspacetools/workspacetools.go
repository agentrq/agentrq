// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package workspacetools is the project and issue tools of a workspace's
// MCP server.
package workspacetools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	projectmapper "github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/teamtools"
	"github.com/mustafaturan/monoflake"

	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcphint"
)

// The project and issue tools: a workspace's agent works on the projects the
// workspace is on (its parent's, for a fork), and their issues, as the
// workspace's owner, through the controllers the pages use. Every call reads
// which projects those are again, from the mapping rows and whether the team
// may still read the workspace's tasks: any other project, or its issue, is
// not found, as for someone outside the team. There are no deletes, and no
// archiving.

// TeamProjects are the project controller's methods the project tool runs.
type TeamProjects interface {
	GetProject(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectDetail, error)
	CreateProject(ctx context.Context, req projectentity.CreateProjectRequest) (projectentity.ProjectDetail, error)
	UpdateProject(ctx context.Context, req projectentity.UpdateProjectRequest) (projectentity.Project, error)
	CreateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	UpdateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	WorkspaceProjects(ctx context.Context, userID, workspaceID int64, milestones bool) ([]projectentity.WorkspaceProject, error)
}

// TeamIssues are the issue controller's methods the issue tool runs.
type TeamIssues interface {
	SearchIssues(ctx context.Context, req projectentity.SearchIssuesRequest) (projectentity.IssuePage, error)
	GetIssue(ctx context.Context, ref projectentity.IssueRef) (projectentity.IssueDetail, error)
	CreateIssue(ctx context.Context, req projectentity.CreateIssueRequest) (projectentity.IssueDetail, error)
	UpdateIssue(ctx context.Context, req projectentity.UpdateIssueRequest) (projectentity.Issue, error)
}

// TeamShares lists the teams an owner's workspace is shared with, and the
// teams the owner is in.
type TeamShares interface {
	ListShares(ctx context.Context, userID, workspaceID int64) ([]entity.WorkspaceShare, error)
	ListTeams(ctx context.Context, userID int64) ([]entity.Team, error)
}

// TeamParts are what the project and issue tools run on.
type TeamParts struct {
	Projects TeamProjects
	Issues   TeamIssues
	Shares   TeamShares
}

// Host is the workspace's server the tools are added to.
type Host interface {
	OwnerID() int64
	WorkspaceID() int64
	ContentID() int64
	CountToolCall(ctx context.Context, req *mcp.CallToolRequest, name string)
	AsAgent(ctx context.Context, req *mcp.CallToolRequest) context.Context
	CallerTask(ctx context.Context, req *mcp.CallToolRequest) (entity.Task, bool)
}

// workspaceTools are the project and issue tools of one workspace's server.
type workspaceTools struct {
	host      Host
	teamParts TeamParts
}

// Extension is the project and issue tools, with their controllers, and
// workspace get's projects, for the server h.
func Extension(h Host, p TeamParts) mcpctl.Extension {
	ps := &workspaceTools{host: h, teamParts: p}
	return mcpctl.Extension{
		Tools: []mcpctl.ExtraTool{
			{Name: "project", Summary: "The team projects this workspace works on, and their milestones.", Description: ProjectToolDescription,
				Annotations: mcphint.Write("This workspace's team projects"), Actions: ps.projectActions()},
			{Name: "issue", Summary: "The issues of this workspace's projects.", Description: IssueToolDescription,
				Annotations: mcphint.Write("Issues of this workspace's projects"), Actions: ps.issueActions()},
		},
		WorkspaceToolDescription: WorkspaceProjectsToolDescription,
		WorkspaceGetSummary:      "Get this workspace's title, mission description and team projects.",
		WorkspaceGet:             ps.workspaceProjects,
	}
}

const (
	// WorkspaceProjectsToolDescription is the workspace tool's description
	// on a server with Projects on.
	WorkspaceProjectsToolDescription = "This workspace. Two inputs: action, and payload, the action's fields; help gives an action's payload and an example. " +
		"get: the workspace's title, mission and team projects. publishEvent {name, taskId, payload}: publishes a named event so subscriber workspaces get their trigger tasks."
)

type (
	WorkspaceGetProjectParams struct {
		teamtools.OneProject
	}
	WorkspaceCreateProjectParams struct {
		TeamID string `json:"teamId,omitempty" jsonschema:"The team, needed only when this workspace is shared with more than one"`
		teamtools.NewProject
		teamtools.FirstProjectKey
	}
	WorkspaceUpdateProjectParams struct {
		teamtools.ProjectEdit
		Status *string `json:"status,omitempty" jsonschema:"backlog, notstarted, ongoing, blocked, completed or rejected; archiving is left to people"`
		teamtools.ProjectPlanEdit
	}
	WorkspaceAddMilestoneParams struct {
		teamtools.NewMilestone
	}
	WorkspaceUpdateMilestoneParams struct {
		teamtools.MilestoneEdit
	}
	WorkspaceSearchIssuesParams struct {
		teamtools.IssueFilter
	}
	WorkspaceGetIssueParams struct {
		teamtools.OneIssue
	}
	WorkspaceCreateIssueParams struct {
		ProjectID string `json:"projectId,omitempty" jsonschema:"The project it is in; left out, the project of the issue your task is on, else this workspace's only project"`
		teamtools.NewIssue
	}
	WorkspaceUpdateIssueParams struct {
		teamtools.IssueEdit
		teamtools.IssuePlanEdit
	}
)

const (
	ProjectToolDescription = "The team projects this workspace works on, listed by workspace get, and their milestones. Two inputs: action, and payload, the action's fields; help gives an action's payload and an example. " +
		"get {projectId}: a project with its milestones, links, workspaces and version. " +
		"create {name}: a project in a team this workspace is shared with (teamId when more than one), with this workspace on it; at most 10 a minute; a team without an issue key needs issueKey and teamVersion first. " +
		"update {projectId, version}: changes only the fields sent; archiving, and changing an archived project, are left to people. " +
		"addMilestone {projectId, name}, updateMilestone {projectId, milestoneId, version}. " +
		"Any other project is not found. Nothing is deleted here. " +
		"Create a project or a milestone only when your task asks for one."
	IssueToolDescription = "The issues of this workspace's projects, named by id or identifier like ENG-42. Two inputs: action, and payload, the action's fields; help gives an action's payload and an example. " +
		"search {q, projectId, status, assignee, workedBy, parentId, blocked}: issues of projects that are not archived. " +
		"get {issueId}: an issue with its sub-issues, the tasks that worked on it, links, blockedBy, blocks and version. " +
		"create {title}: in projectId, else the project of the issue your task is on, else this workspace's only project; parentId makes a sub-issue; at most 10 a minute. " +
		"update {issueId, version}: changes only the fields sent; status is refused while a task is open on it, since it follows that task. " +
		"An issue of any other project is not found. Nothing is deleted here. " +
		"Work on an issue happens through the task on it: report there, and its status follows the task. " +
		"create is for a finding outside your task: search for it first, and file one issue per finding."
)

func (ps *workspaceTools) projectActions() []mcpctl.ToolAction {
	return []mcpctl.ToolAction{
		mcpctl.NewToolAction("get", "Get a project with its description, milestones, links, workspaces and version.", ps.handleGetProject).
			WithDetails("Only the projects workspace get lists; any other is not found.").
			WithExample(`{"projectId": "0nCjb0R908y"}`).
			ReadOnly(),
		mcpctl.NewToolAction("create", "Create a project in a team this workspace is shared with, and put this workspace on it.", ps.handleCreateProject).
			WithDetails("Only when your task asks for a project. The team is the one this workspace is shared with with its tasks visible; send teamId when there is more than one. The lead is the workspace's owner unless leadUserId names another member. Limited to 10 a minute per account, as on the page. A team needs its issue key, 3 capital letters set once, before its first project: send issueKey and teamVersion when the refusal asks for them.").
			WithExample(`{"name": "Launch", "summary": "Ship the public beta", "status": "notstarted", "targetDate": "2027-02-01"}`),
		mcpctl.NewToolAction("update", "Update a project: only the fields sent change.", ps.handleUpdateProject).
			WithDetails("Send the version you read; a change made since is refused with the version now, and you read it again. A project is archived, changed while archived, or brought back only by people, on its page.").
			WithExample(`{"projectId": "0nCjb0R908y", "version": 2, "status": "ongoing"}`),
		mcpctl.NewToolAction("addMilestone", "Add a milestone to a project.", ps.handleAddMilestone).
			WithDetails("Only when your task asks for a milestone.").
			WithExample(`{"projectId": "0nCjb0R908y", "name": "Beta", "targetDate": "2027-01-20"}`),
		mcpctl.NewToolAction("updateMilestone", "Update a milestone: only the fields sent change.", ps.handleUpdateMilestone).
			WithExample(`{"projectId": "0nCjb0R908y", "milestoneId": "0nCmX7TfquC", "version": 1, "name": "Beta 1"}`),
	}
}

func (ps *workspaceTools) issueActions() []mcpctl.ToolAction {
	return []mcpctl.ToolAction{
		mcpctl.NewToolAction("search", "Find issues of this workspace's projects by title words or identifier, and filters.", ps.handleSearchIssues).
			WithDetails("Issues of archived projects are never listed; get still reads one. Without projectId it searches every project of the workspace in one team: send projectId when they are in more than one. Rows leave the description out. blockedByOpen counts the open issues (backlog, notstarted, ongoing or blocked) each is blocked by, and openBlockers gives the identifiers of the first three; blocked: true keeps only those with one, false those with none.").
			WithExample(`{"q": "login", "status": "backlog,notstarted", "assignee": "unassigned"}`).
			ReadOnly(),
		mcpctl.NewToolAction("get", "Get an issue with its parent, sub-issues, the tasks that worked on it, its links, and the issues it is blocked by and blocks.", ps.handleGetIssue).
			WithExample(`{"issueId": "ENG-42"}`).
			ReadOnly(),
		mcpctl.NewToolAction("create", "File an issue in one of this workspace's projects; with parentId, a sub-issue.", ps.handleCreateIssue).
			WithDetails("For a finding outside your task: search for it first, and file one issue per finding. Without projectId it goes in the project of the issue your task is on, else in the workspace's only project. Limited to 10 a minute per account, as on the page. Sub-issues are one level deep, in their parent's project.").
			WithExample(`{"title": "Fix the login redirect", "priority": "high", "parentId": "0nDT2iTEWWq"}`),
		mcpctl.NewToolAction("update", "Update an issue: only the fields sent change.", ps.handleUpdateIssue).
			WithDetails("Send the version you read; it is also refused when its sub-issues changed meanwhile: read it again and retry. The assignee is a team member. The status is set by hand only while no task is open on the issue; while one is, your own included, it follows that task. An issue stays in its project.").
			WithExample(`{"issueId": "ENG-42", "version": 3, "assigneeUserId": "0ZzhYQG2qtl"}`),
	}
}

var (
	// errNoProjects is a workspace on no project and shared with no team.
	errNoProjects = errors.New("this workspace is on no project and shared with no team: share it with a team, with its tasks visible, from its settings; then create a project here, or add it from a project's page")
	// errNoProject is a workspace on no project yet.
	errNoProject = errors.New("this workspace is on no project: create one with project create, or ask for it to be added from a project's page")
	errArchiving = errors.New("archiving a project is left to people, on its page, as deleting is: set another status")
	// errArchived is a change to an archived project, which would bring
	// it back or work on it under the people who put it away.
	errArchived = errors.New("this project is archived: changing it, or bringing it back, is left to people, on its page")
)

// teamResult answers a refusal, telling a stale write the version now.
func teamResult(err error) *mcp.CallToolResult {
	var stale *entity.TeamVersionError
	if errors.As(err, &stale) {
		return toolError("%s (version now %d)", err, stale.Version)
	}
	return toolError("%s", err)
}

// reach is the projects this workspace works on now, archived ones
// included; none at all is told how to get one.
func (ps *workspaceTools) reach(ctx context.Context) ([]projectentity.WorkspaceProject, error) {
	return ps.teamParts.Projects.WorkspaceProjects(ctx, ps.host.OwnerID(), ps.host.WorkspaceID(), false)
}

// noProject is the refusal for a workspace that reaches no project: how to
// get one, depending on whether it is shared with a team at all.
func (ps *workspaceTools) noProject(ctx context.Context) error {
	shares, err := ps.taskShares(ctx)
	if err != nil {
		return err
	}
	if len(shares) == 0 {
		return errNoProjects
	}
	return errNoProject
}

// notReached is the answer for a project or an issue asked for by id when
// the workspace reaches none: not found, and how to get one.
func (ps *workspaceTools) notReached(ctx context.Context) error {
	hint := ps.noProject(ctx)
	if hint == errNoProjects || hint == errNoProject {
		return fmt.Errorf("%w: %w", entity.ErrNotFound, hint)
	}
	return hint
}

// taskShares are the teams this workspace is shared with, its tasks visible.
func (ps *workspaceTools) taskShares(ctx context.Context) ([]entity.WorkspaceShare, error) {
	shares, err := ps.teamParts.Shares.ListShares(ctx, ps.host.OwnerID(), ps.host.ContentID())
	return slices.DeleteFunc(shares, func(s entity.WorkspaceShare) bool { return !s.Tasks }), err
}

// project is one of the projects this workspace works on, by its id, and
// the ref a call on it takes; any other is not found.
func (ps *workspaceTools) project(ctx context.Context, projectID string) (projectentity.ProjectRef, error) {
	ref, _, err := ps.projectOf(ctx, projectID)
	return ref, err
}

// openProject is project for a write: an archived project is refused.
func (ps *workspaceTools) openProject(ctx context.Context, projectID string) (projectentity.ProjectRef, error) {
	ref, p, err := ps.projectOf(ctx, projectID)
	if err == nil && p.Status == projectentity.ProjectStatusArchived {
		err = errArchived
	}
	return ref, err
}

// projectOf is project, with the project as the workspace's list has it.
func (ps *workspaceTools) projectOf(ctx context.Context, projectID string) (projectentity.ProjectRef, projectentity.Project, error) {
	if _, err := teamtools.PartID("projectId", projectID); err != nil {
		return projectentity.ProjectRef{}, projectentity.Project{}, err
	}
	projects, err := ps.reach(ctx)
	if err != nil {
		return projectentity.ProjectRef{}, projectentity.Project{}, err
	}
	return ps.projectIn(ctx, projects, projectID)
}

// projectIn is the project of projects, as reach read them, by its id, and
// the ref a call on it takes; any other is not found. Looking it up in the
// list already read, rather than reading again, keeps one call's answer to
// one list.
func (ps *workspaceTools) projectIn(ctx context.Context, projects []projectentity.WorkspaceProject, projectID string) (projectentity.ProjectRef, projectentity.Project, error) {
	id, err := teamtools.PartID("projectId", projectID)
	if err != nil {
		return projectentity.ProjectRef{}, projectentity.Project{}, err
	}
	for _, p := range projects {
		if p.Project.ID == id {
			return projectentity.ProjectRef{UserID: ps.host.OwnerID(), TeamID: p.Project.TeamID, ProjectID: id}, p.Project, nil
		}
	}
	if len(projects) == 0 {
		return projectentity.ProjectRef{}, projectentity.Project{}, ps.notReached(ctx)
	}
	return projectentity.ProjectRef{}, projectentity.Project{}, entity.ErrNotFound
}

// asAgent attributes a write to this workspace and the calling agent, as a
// task's writes are, so a project's or an issue's history names them.
func (ps *workspaceTools) asAgent(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	return ps.host.AsAgent(ctx, req)
}

func (ps *workspaceTools) handleGetProject(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceGetProjectParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "getProject")
	ref, err := ps.project(ctx, args.ProjectID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	d, err := ps.teamParts.Projects.GetProject(ctx, ref)
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromProjectDetailEntityToHTTPResponse(d)), nil, nil
}

// createTeam is the team a project is created in: one this workspace is
// shared with, its tasks visible, which teamId names when there is more
// than one.
func (ps *workspaceTools) createTeam(ctx context.Context, named string) (int64, error) {
	shares, err := ps.taskShares(ctx)
	if err != nil {
		return 0, err
	}
	if named != "" {
		id, err := teamtools.PartID("teamId", named)
		if err != nil {
			return 0, err
		}
		for _, s := range shares {
			if s.TeamID == id {
				return id, nil
			}
		}
		return 0, entity.ErrNotFound
	}
	switch len(shares) {
	case 0:
		return 0, errors.New("this workspace is shared with no team with its tasks visible: share it from its settings first")
	case 1:
		return shares[0].TeamID, nil
	}
	names := make([]string, len(shares))
	for i, s := range shares {
		names[i] = fmt.Sprintf("%s (%s)", s.TeamName, monoflake.ID(s.TeamID).String())
	}
	return 0, fmt.Errorf("this workspace is shared with %d teams: send teamId, one of %s", len(shares), strings.Join(names, ", "))
}

func (ps *workspaceTools) handleCreateProject(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceCreateProjectParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "createProject")
	if args.Status != nil && projectentity.ParseProjectStatus(*args.Status) == projectentity.ProjectStatusArchived {
		return teamResult(errArchiving), nil, nil
	}
	f := args.NewProject.Fields()
	if f == nil {
		return teamResult(teamtools.ErrLeadID), nil, nil
	}
	teamID, err := ps.createTeam(ctx, args.TeamID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	if f.LeadUserID == nil {
		owner := ps.host.OwnerID()
		f.LeadUserID = &owner
	}
	d, err := ps.teamParts.Projects.CreateProject(ps.asAgent(ctx, req), projectentity.CreateProjectRequest{UserID: ps.host.OwnerID(), TeamID: teamID,
		Fields: *f, IssueKey: args.IssueKey, TeamVersion: args.TeamVersion, WorkspaceID: ps.host.WorkspaceID()})
	if err != nil {
		err = ps.keyHint(ctx, teamID, err)
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromProjectDetailEntityToHTTPResponse(d)), nil, nil
}

// keyHint adds to a refusal to create a team's project what its first one
// needs while the team has no issue key: the team's version, which no tool
// here reads otherwise. Any other refusal is answered as it is.
func (ps *workspaceTools) keyHint(ctx context.Context, teamID int64, err error) error {
	teams, lerr := ps.teamParts.Shares.ListTeams(ctx, ps.host.OwnerID())
	if lerr != nil {
		return err
	}
	for _, t := range teams {
		if t.ID == teamID && t.IssueKey == "" {
			return fmt.Errorf("%w. The team has no issue key yet: send issueKey, 3 capital letters set once for good, with teamVersion %d", err, t.Version)
		}
	}
	return err
}

func (ps *workspaceTools) handleUpdateProject(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceUpdateProjectParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "updateProject")
	if args.Status != nil && projectentity.ParseProjectStatus(*args.Status) == projectentity.ProjectStatusArchived {
		return teamResult(errArchiving), nil, nil
	}
	f := teamtools.ProjectChanges(args.ProjectEdit, args.Status, args.ProjectPlanEdit, nil)
	if f == nil {
		return teamResult(teamtools.ErrLeadID), nil, nil
	}
	ref, err := ps.openProject(ctx, args.ProjectID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	p, err := ps.teamParts.Projects.UpdateProject(ps.asAgent(ctx, req), projectentity.UpdateProjectRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		ProjectID: ref.ProjectID, Version: args.Version, Fields: *f})
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromProjectEntityToHTTPResponse(p)), nil, nil
}

func (ps *workspaceTools) handleAddMilestone(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceAddMilestoneParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "addProjectMilestone")
	ref, err := ps.openProject(ctx, args.ProjectID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	m, err := ps.teamParts.Projects.CreateMilestone(ps.asAgent(ctx, req), ref, args.NewMilestone.Fields())
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromProjectMilestoneEntityToHTTPResponse(m)), nil, nil
}

func (ps *workspaceTools) handleUpdateMilestone(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceUpdateMilestoneParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "updateProjectMilestone")
	ref, err := ps.openProject(ctx, args.ProjectID)
	if err == nil {
		ref, err = args.MilestoneRef(ref)
	}
	if err != nil {
		return teamResult(err), nil, nil
	}
	m, err := ps.teamParts.Projects.UpdateMilestone(ps.asAgent(ctx, req), ref, args.MilestoneEdit.Fields())
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromProjectMilestoneEntityToHTTPResponse(m)), nil, nil
}

// openProjects are the projects of reach that are not archived.
func openProjects(reach []projectentity.WorkspaceProject) []projectentity.WorkspaceProject {
	return slices.DeleteFunc(slices.Clone(reach), func(p projectentity.WorkspaceProject) bool {
		return p.Project.Status == projectentity.ProjectStatusArchived
	})
}

// teamsOf are the teams of projects, each once, in their order.
func teamsOf(projects []projectentity.WorkspaceProject) []int64 {
	var teams []int64
	for _, p := range projects {
		if !slices.Contains(teams, p.Project.TeamID) {
			teams = append(teams, p.Project.TeamID)
		}
	}
	return teams
}

// projectNames names projects for a refusal: each name with its id.
func projectNames(projects []projectentity.WorkspaceProject) string {
	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = fmt.Sprintf("%s (%s)", p.Project.Name, monoflake.ID(p.Project.ID).String())
	}
	return strings.Join(names, ", ")
}

// keyed are the projects of the team whose issue key is key; an error when
// two of the workspace's teams use it.
func keyed(projects []projectentity.WorkspaceProject, key string) ([]projectentity.WorkspaceProject, error) {
	out := slices.DeleteFunc(slices.Clone(projects), func(p projectentity.WorkspaceProject) bool { return p.TeamKey != key })
	if len(teamsOf(out)) > 1 {
		return nil, fmt.Errorf("the key %s is used by more than one team this workspace works with: send the issue's id", key)
	}
	return out, nil
}

// issue is an issue of a project this workspace works on, by its id or its
// identifier, with its ref by id; any other is not found.
func (ps *workspaceTools) issue(ctx context.Context, issue string) (projectentity.IssueRef, projectentity.IssueDetail, error) {
	ref, err := teamtools.IssueRef(issue, ps.host.OwnerID())
	if err != nil {
		return projectentity.IssueRef{}, projectentity.IssueDetail{}, err
	}
	projects, err := ps.reach(ctx)
	if err != nil {
		return projectentity.IssueRef{}, projectentity.IssueDetail{}, err
	}
	if len(projects) == 0 {
		return projectentity.IssueRef{}, projectentity.IssueDetail{}, ps.notReached(ctx)
	}
	if ref.Key != "" {
		if projects, err = keyed(projects, ref.Key); err != nil {
			return projectentity.IssueRef{}, projectentity.IssueDetail{}, err
		}
	}
	for _, team := range teamsOf(projects) {
		ref.TeamID = team
		d, err := ps.teamParts.Issues.GetIssue(ctx, *ref)
		if errors.Is(err, entity.ErrNotFound) {
			continue
		}
		if err != nil {
			return projectentity.IssueRef{}, projectentity.IssueDetail{}, err
		}
		if inReach(projects, d.Issue.ProjectID) {
			d.BlockedBy, d.Blocks = titledInReach(projects, d.BlockedBy), titledInReach(projects, d.Blocks)
			return projectentity.IssueRef{UserID: ps.host.OwnerID(), TeamID: team, IssueID: d.Issue.ID}, d, nil
		}
	}
	return projectentity.IssueRef{}, projectentity.IssueDetail{}, entity.ErrNotFound
}

// inReach is whether project is one of projects.
func inReach(projects []projectentity.WorkspaceProject, project int64) bool {
	return slices.ContainsFunc(projects, func(p projectentity.WorkspaceProject) bool { return p.Project.ID == project })
}

// titledInReach are an issue's blockers, or the issues it blocks, with the
// title of each in a project the workspace is not on left out: the agent
// sees that it waits, and on what, but reads no more of another project
// than a search row's openBlockers gives.
func titledInReach(projects []projectentity.WorkspaceProject, edges []projectentity.IssueBlocker) []projectentity.IssueBlocker {
	for i := range edges {
		if !inReach(projects, edges[i].ProjectID) {
			edges[i].Title = ""
		}
	}
	return edges
}

func (ps *workspaceTools) handleSearchIssues(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceSearchIssuesParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "searchIssues")
	reach, err := ps.reach(ctx)
	if err != nil {
		return teamResult(err), nil, nil
	}
	if len(reach) == 0 {
		return teamResult(ps.noProject(ctx)), nil, nil
	}
	in := openProjects(reach)
	if args.ProjectID != "" {
		_, p, err := ps.projectIn(ctx, reach, args.ProjectID)
		if err != nil {
			return teamResult(err), nil, nil
		}
		if err := teamtools.Searchable(p); err != nil {
			return teamResult(err), nil, nil
		}
		in = []projectentity.WorkspaceProject{{Project: p}}
	} else if ref, _ := teamtools.IssueRef(args.Q, ps.host.OwnerID()); ref != nil && ref.Key != "" {
		if in, err = keyed(in, ref.Key); err != nil {
			return teamResult(err), nil, nil
		}
		if len(in) == 0 {
			return textResult("%s", projectmapper.FromIssuePageEntityToHTTPResponse(projectentity.IssuePage{Issues: []projectentity.Issue{}})), nil, nil
		}
	}
	teams := teamsOf(in)
	switch {
	case len(teams) == 0:
		return teamResult(errors.New("every project of this workspace is archived: get an issue by its id or identifier")), nil, nil
	case len(teams) > 1:
		return teamResult(fmt.Errorf("this workspace works on projects of %d teams: send projectId, one of %s", len(teams), projectNames(in))), nil, nil
	}
	rq := args.IssueFilter.Request(ps.host.OwnerID(), teams[0])
	if rq == nil {
		return teamResult(teamtools.ErrIssueFilter), nil, nil
	}
	if rq.ProjectID == 0 {
		for _, p := range in {
			rq.ProjectIDs = append(rq.ProjectIDs, p.Project.ID)
		}
	}
	page, err := ps.teamParts.Issues.SearchIssues(ctx, *rq)
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromIssuePageEntityToHTTPResponse(page)), nil, nil
}

func (ps *workspaceTools) handleGetIssue(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceGetIssueParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "getIssue")
	_, d, err := ps.issue(ctx, args.IssueID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromIssueDetailEntityToHTTPResponse(d)), nil, nil
}

// issueProject is the project an issue is filed in when the call names
// none: the project of the issue the calling task is on, else the
// workspace's only project that is not archived.
func (ps *workspaceTools) issueProject(ctx context.Context, req *mcp.CallToolRequest) (projectentity.ProjectRef, error) {
	if t, ok := ps.host.CallerTask(ctx, req); ok {
		if t.IssueID != 0 {
			_, d, err := ps.issue(ctx, monoflake.ID(t.IssueID).String())
			if err != nil {
				return projectentity.ProjectRef{}, err
			}
			return projectentity.ProjectRef{UserID: ps.host.OwnerID(), TeamID: d.Issue.TeamID, ProjectID: d.Issue.ProjectID}, nil
		}
	}
	reach, err := ps.reach(ctx)
	if err != nil {
		return projectentity.ProjectRef{}, err
	}
	in := openProjects(reach)
	switch len(in) {
	case 0:
		if len(reach) == 0 {
			return projectentity.ProjectRef{}, ps.noProject(ctx)
		}
		return projectentity.ProjectRef{}, errors.New("every project of this workspace is archived: an issue goes in one that is not")
	case 1:
		return projectentity.ProjectRef{UserID: ps.host.OwnerID(), TeamID: in[0].Project.TeamID, ProjectID: in[0].Project.ID}, nil
	}
	return projectentity.ProjectRef{}, fmt.Errorf("this workspace works on %d projects: send projectId, one of %s", len(in), projectNames(in))
}

func (ps *workspaceTools) handleCreateIssue(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceCreateIssueParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "createIssue")
	var ref projectentity.ProjectRef
	var err error
	if args.ProjectID != "" {
		ref, err = ps.project(ctx, args.ProjectID)
	} else {
		ref, err = ps.issueProject(ctx, req)
	}
	if err != nil {
		return teamResult(err), nil, nil
	}
	f := args.NewIssue.Fields(monoflake.ID(ref.ProjectID).String())
	if f == nil {
		return teamResult(teamtools.ErrIssueIDs), nil, nil
	}
	d, err := ps.teamParts.Issues.CreateIssue(ps.asAgent(ctx, req), projectentity.CreateIssueRequest{UserID: ref.UserID, TeamID: ref.TeamID, Fields: *f})
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromIssueDetailEntityToHTTPResponse(d)), nil, nil
}

func (ps *workspaceTools) handleUpdateIssue(ctx context.Context, req *mcp.CallToolRequest, args WorkspaceUpdateIssueParams) (*mcp.CallToolResult, any, error) {
	ps.host.CountToolCall(ctx, req, "updateIssue")
	f := teamtools.IssueChanges(args.IssueEdit, nil, args.IssuePlanEdit, nil)
	if f == nil {
		return teamResult(teamtools.ErrIssueIDs), nil, nil
	}
	ref, _, err := ps.issue(ctx, args.IssueID)
	if err != nil {
		return teamResult(err), nil, nil
	}
	i, err := ps.teamParts.Issues.UpdateIssue(ps.asAgent(ctx, req), projectentity.UpdateIssueRequest{UserID: ref.UserID, TeamID: ref.TeamID,
		IssueID: ref.IssueID, Version: args.Version, Fields: *f})
	if err != nil {
		return teamResult(err), nil, nil
	}
	return textResult("%s", projectmapper.FromIssueEntityToHTTPResponse(i)), nil, nil
}

// workspaceProjects is what workspace get adds: the projects this
// workspace works on that are not archived, with their milestones, or
// nothing when there are none or they cannot be read.
func (ps *workspaceTools) workspaceProjects(ctx context.Context) string {
	projects, err := ps.teamParts.Projects.WorkspaceProjects(ctx, ps.host.OwnerID(), ps.host.WorkspaceID(), true)
	if err != nil {
		return ""
	}
	if projects = openProjects(projects); len(projects) == 0 {
		return ""
	}
	return "\n\nProjects (the project and issue tools work on these):\n" + string(projectmapper.FromWorkspaceProjectEntitiesToHTTPResponse(projects))
}

func textResult(format string, args ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}}
}

func toolError(format string, args ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}}
}
