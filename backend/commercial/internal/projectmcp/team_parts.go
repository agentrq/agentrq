// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/agentrq/agentrq/backend/commercial/internal/teamtools"
	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/service/mcphint"
)

// The supervisor reaches every project of the person's teams, as the pages
// do: the project and issue controllers check membership on every call, so
// the tools here only work out which team a call means and who made it.

// ProjectTools are the project controller's methods the project tool runs.
type ProjectTools interface {
	SearchProjects(ctx context.Context, req projectentity.SearchProjectsRequest) (projectentity.ProjectPage, error)
	GetProject(ctx context.Context, ref projectentity.ProjectRef) (projectentity.ProjectDetail, error)
	CreateProject(ctx context.Context, req projectentity.CreateProjectRequest) (projectentity.ProjectDetail, error)
	UpdateProject(ctx context.Context, req projectentity.UpdateProjectRequest) (projectentity.Project, error)
	CreateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	UpdateMilestone(ctx context.Context, ref projectentity.ProjectRef, f projectentity.MilestoneFields) (projectentity.ProjectMilestone, error)
	AddLink(ctx context.Context, req projectentity.AddProjectLinkRequest) (projectentity.ProjectLink, error)
	RemoveLink(ctx context.Context, ref projectentity.ProjectRef) error
}

// IssueTools are the issue controller's methods the issue tool runs.
type IssueTools interface {
	SearchIssues(ctx context.Context, req projectentity.SearchIssuesRequest) (projectentity.IssuePage, error)
	GetIssue(ctx context.Context, ref projectentity.IssueRef) (projectentity.IssueDetail, error)
	CreateIssue(ctx context.Context, req projectentity.CreateIssueRequest) (projectentity.IssueDetail, error)
	UpdateIssue(ctx context.Context, req projectentity.UpdateIssueRequest) (projectentity.Issue, error)
	WorkOnIssue(ctx context.Context, req projectentity.WorkOnIssueRequest) (projectentity.WorkOnIssueResponse, error)
	ListHistory(ctx context.Context, ref projectentity.IssueRef) (projectentity.IssueActivityPage, error)
	AddLink(ctx context.Context, req projectentity.AddIssueLinkRequest) (projectentity.IssueLink, error)
	RemoveLink(ctx context.Context, ref projectentity.IssueRef) error
	AddBlocker(ctx context.Context, req projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error)
	RemoveBlocker(ctx context.Context, req projectentity.IssueBlockerRequest) (projectentity.IssueDetail, error)
}

// supervisorTools are the project and issue tools of the account's server.
type supervisorTools struct {
	host     coremcp.Host
	projects ProjectTools
	issues   IssueTools
	teams    TeamLister
}

// Parts are what the tools run on: the project and issue controllers, the
// account's teams, and an event's issues.
type Parts struct {
	Projects    ProjectTools
	Issues      IssueTools
	Teams       TeamLister
	EventIssues EventIssues
}

// EventIssues lists the issues an event's triggers created in the teams a
// user is in, as the event's page lists them.
type EventIssues interface {
	ListEventIssues(ctx context.Context, userID, eventID int64) ([]projectentity.Issue, error)
}

// Extension is the project and issue tools on p, for the account's server.
func Extension(p Parts) func(coremcp.Host) coremcp.Extension {
	return func(h coremcp.Host) coremcp.Extension {
		s := &supervisorTools{host: h, projects: p.Projects, issues: p.Issues, teams: p.Teams}
		e := coremcp.Extension{
			Tools: []coremcp.Tool{
				{ExtraTool: mcpevent.ExtraTool{Name: "project", Summary: "A team's projects, their milestones and links.", Description: projectToolDescription,
					Annotations: mcphint.Overwrite("Manage a team's projects"), Actions: s.projectActions()},
					Setup: "Plan a team's projects, their milestones and links."},
				{ExtraTool: mcpevent.ExtraTool{Name: "issue", Summary: "A team's issues, and starting work on one.", Description: issueToolDescription,
					Annotations: mcphint.Overwrite("Manage a team's issues"), Actions: s.issueActions()},
					Setup: "File, find and start work on a team's issues."},
			},
			Instructions: "- `project`, `issue`: the person's teams' projects and issues; `issue` workOn starts a task on one.\n",
		}
		if p.EventIssues != nil {
			e.EventIssues = func(ctx context.Context, userID, eventID int64) (any, error) {
				issues, err := p.EventIssues.ListEventIssues(ctx, userID, eventID)
				if err != nil {
					return nil, err
				}
				out := make([]projectview.Issue, len(issues))
				for i, iss := range issues {
					out[i] = projectmapper.FromIssueEntityToView(iss)
					out[i].Description = ""
				}
				return out, nil
			}
		}
		return e
	}
}

// TeamLister lists the teams an account is in.
type TeamLister interface {
	ListTeams(ctx context.Context, userID int64) ([]entity.Team, error)
}

var errNoTeamTools = errors.New("projects and issues are not available on this server")

// caller is the account a call is made for, as its id.
func caller(ctx context.Context) int64 {
	return coremcp.CallerID(ctx)
}

// teamID is the team a call works in: the one it names, else the account's
// only team. An account in more than one team must name one, and is told
// which it has.
func (s *supervisorTools) teamID(ctx context.Context, userID int64, named string) (int64, error) {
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
func (s *supervisorTools) keyTeam(ctx context.Context, userID int64, key string) (int64, error) {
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
func (s *supervisorTools) keyHint(ctx context.Context, userID, teamID int64, err error) error {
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
func (s *supervisorTools) issueRef(ctx context.Context, userID int64, teamID, issue string) (projectentity.IssueRef, error) {
	ref, err := teamtools.IssueRef(issue, userID)
	if err != nil {
		return projectentity.IssueRef{}, err
	}
	if ref.Key != "" && teamID == "" {
		ref.TeamID, err = s.keyTeam(ctx, userID, ref.Key)
	} else {
		ref.TeamID, err = s.teamID(ctx, userID, teamID)
	}
	return *ref, err
}

// issueID is the issue a write names, as its id: an identifier is read
// first, since a write names the row it changes.
func (s *supervisorTools) issueID(ctx context.Context, userID int64, teamID, issue string) (projectentity.IssueRef, error) {
	ref, err := s.issueRef(ctx, userID, teamID, issue)
	if err != nil || ref.IssueID != 0 {
		return ref, err
	}
	d, err := s.issues.GetIssue(ctx, ref)
	if err != nil {
		return projectentity.IssueRef{}, err
	}
	return projectentity.IssueRef{UserID: userID, TeamID: ref.TeamID, IssueID: d.Issue.ID}, nil
}
