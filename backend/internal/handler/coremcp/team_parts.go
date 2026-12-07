// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// The supervisor reaches every project of the person's teams, as the pages
// do: the project and issue controllers check membership on every call, so
// the tools here only work out which team a call means and who made it.

// ProjectTools are the project controller's methods the project tool runs.
type ProjectTools interface {
	SearchProjects(ctx context.Context, req entity.SearchProjectsRequest) (entity.ProjectPage, error)
	GetProject(ctx context.Context, ref entity.ProjectRef) (entity.ProjectDetail, error)
	CreateProject(ctx context.Context, req entity.CreateProjectRequest) (entity.ProjectDetail, error)
	UpdateProject(ctx context.Context, req entity.UpdateProjectRequest) (entity.Project, error)
	CreateMilestone(ctx context.Context, ref entity.ProjectRef, f entity.MilestoneFields) (entity.ProjectMilestone, error)
	UpdateMilestone(ctx context.Context, ref entity.ProjectRef, f entity.MilestoneFields) (entity.ProjectMilestone, error)
	AddLink(ctx context.Context, req entity.AddProjectLinkRequest) (entity.ProjectLink, error)
	RemoveLink(ctx context.Context, ref entity.ProjectRef) error
}

// IssueTools are the issue controller's methods the issue tool runs.
type IssueTools interface {
	SearchIssues(ctx context.Context, req entity.SearchIssuesRequest) (entity.IssuePage, error)
	GetIssue(ctx context.Context, ref entity.IssueRef) (entity.IssueDetail, error)
	CreateIssue(ctx context.Context, req entity.CreateIssueRequest) (entity.IssueDetail, error)
	UpdateIssue(ctx context.Context, req entity.UpdateIssueRequest) (entity.Issue, error)
	WorkOnIssue(ctx context.Context, req entity.WorkOnIssueRequest) (entity.WorkOnIssueResponse, error)
	ListHistory(ctx context.Context, ref entity.IssueRef) (entity.IssueActivityPage, error)
	AddLink(ctx context.Context, req entity.AddIssueLinkRequest) (entity.IssueLink, error)
	RemoveLink(ctx context.Context, ref entity.IssueRef) error
	AddBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error)
	RemoveBlocker(ctx context.Context, req entity.IssueBlockerRequest) (entity.IssueDetail, error)
}

// TeamLister lists the teams an account is in.
type TeamLister interface {
	ListTeams(ctx context.Context, userID int64) ([]entity.Team, error)
}

// RegisterTaskAgent files the names of the agent behind a change and
// answers it with their ids, as the workspace server's does.
type RegisterTaskAgent func(ctx context.Context, a entity.TaskAgent) entity.TaskAgent

var errNoTeamTools = errors.New("projects and issues are not available on this server")

// caller is the account a call is made for, as its id.
func caller(ctx context.Context) int64 {
	return monoflake.IDFromBase62(getUserID(ctx)).Int64()
}

// teamID is the team a call works in: the one it names, else the account's
// only team. An account in more than one team must name one, and is told
// which it has.
func (s *WorkspaceServer) teamID(ctx context.Context, userID int64, named string) (int64, error) {
	if named != "" {
		id := monoflake.IDFromBase62(named).Int64()
		if id <= 0 {
			return 0, fmt.Errorf("teamId %q is not an id", named)
		}
		return id, nil
	}
	teams, err := s.teams.ListTeams(ctx, userID)
	if err != nil {
		return 0, err
	}
	switch len(teams) {
	case 0:
		return 0, errors.New("this account is in no team: projects and issues belong to a team, which a person creates on the Teams page")
	case 1:
		return teams[0].ID, nil
	}
	return 0, fmt.Errorf("this account is in %d teams: send teamId, one of %s", len(teams), teamNames(teams))
}

// teamNames names teams for a refusal: each name with its id.
func teamNames(teams []entity.Team) string {
	names := make([]string, len(teams))
	for i, t := range teams {
		names[i] = fmt.Sprintf("%s (%s)", t.Name, monoflake.ID(t.ID).String())
	}
	return strings.Join(names, ", ")
}

// keyTeam is the one team of the account's whose issue key is key, for an
// identifier sent without a team. Two teams can use one key: then the call
// is refused, naming both, so that the caller says which.
func (s *WorkspaceServer) keyTeam(ctx context.Context, userID int64, key string) (int64, error) {
	teams, err := s.teams.ListTeams(ctx, userID)
	if err != nil {
		return 0, err
	}
	var with []entity.Team
	for _, t := range teams {
		if t.IssueKey == key {
			with = append(with, t)
		}
	}
	switch len(with) {
	case 0:
		return 0, entity.ErrNotFound
	case 1:
		return with[0].ID, nil
	}
	return 0, fmt.Errorf("the key %s is used by more than one of this account's teams, %s: send teamId with it, or the issue's id", key, teamNames(with))
}

// keyHint adds to a refusal to create a team's project what its first one
// needs while the team has no issue key: the team's version, which no tool
// here reads otherwise. Any other refusal is answered as it is.
func (s *WorkspaceServer) keyHint(ctx context.Context, userID, teamID int64, err error) error {
	teams, lerr := s.teams.ListTeams(ctx, userID)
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

// issueRef is the issue a call names, by its id or its identifier (ENG-42),
// in the team it names, or for an identifier the team using its key.
func (s *WorkspaceServer) issueRef(ctx context.Context, userID int64, teamID, issue string) (entity.IssueRef, error) {
	ref := apiMapper.FromPathToIssueRefEntity(issue, userID, 0, true)
	if ref == nil {
		return entity.IssueRef{}, fmt.Errorf("issueId %q is neither an issue's id nor an identifier like ENG-42", issue)
	}
	var err error
	if ref.Key != "" && teamID == "" {
		ref.TeamID, err = s.keyTeam(ctx, userID, ref.Key)
	} else {
		ref.TeamID, err = s.teamID(ctx, userID, teamID)
	}
	return *ref, err
}

// issueID is the issue a write names, as its id: an identifier is read
// first, since a write names the row it changes.
func (s *WorkspaceServer) issueID(ctx context.Context, userID int64, teamID, issue string) (entity.IssueRef, error) {
	ref, err := s.issueRef(ctx, userID, teamID, issue)
	if err != nil || ref.IssueID != 0 {
		return ref, err
	}
	d, err := s.issues.GetIssue(ctx, ref)
	if err != nil {
		return entity.IssueRef{}, err
	}
	return entity.IssueRef{UserID: userID, TeamID: ref.TeamID, IssueID: d.Issue.ID}, nil
}

// asSupervisor attributes a write to the account's supervisor workspace,
// the one crud's task path finds (the first not archived), and to its
// agent, as a task's writes are: so a project or issue it creates, and the
// issue's history, say the supervisor did it. It is also an agent's write,
// so a task it starts is created by an agent. The agent is the client's own
// name, else the agent attached to the supervisor workspace: this server is
// stateless, and a client older than protocol 2026-07-28 names itself only
// in a handshake its tool calls never see. A write whose workspace cannot be
// read is refused rather than put down to the person.
func (s *WorkspaceServer) asSupervisor(ctx context.Context, req *mcp.CallToolRequest) (context.Context, error) {
	ctx = entity.WithOrigin(ctx, entity.OriginMCP)
	res, err := s.crud.ListWorkspaces(ctx, entity.ListWorkspacesRequest{UserID: getUserID(ctx)})
	if err != nil {
		return ctx, err
	}
	var sup int64
	for _, w := range res.Workspaces {
		if w.Name == agentlaunch.SupervisorWorkspaceName && w.ForkOfID == 0 {
			sup = w.ID
			break
		}
	}
	if sup == 0 {
		return ctx, nil
	}
	ctx = entity.WithAgentWorkspace(ctx, sup)
	if s.registerAgent == nil {
		return ctx, nil
	}
	agent := entity.TaskAgent{Name: clientName(req)}
	if s.agents != nil {
		if c := s.agents.AgentClient(sup); agent.Name == "" && c != nil {
			agent.Name = c.Name
		}
		if m := s.agents.AgentModels(sup); m != nil {
			agent.Model = m.CurrentModelName()
		}
	}
	if agent.Name == "" {
		return ctx, nil
	}
	return entity.WithTaskAgent(ctx, s.registerAgent(ctx, agent)), nil
}

// clientName is the name the calling client gave itself, if it did.
func clientName(req *mcp.CallToolRequest) string {
	if req == nil || req.Session == nil {
		return ""
	}
	p := req.Session.InitializeParams()
	if p == nil || p.ClientInfo == nil {
		return ""
	}
	return p.ClientInfo.Name
}
