// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package projects adds teams' projects and issues to the core server: their
// tables, config block, repository hooks, and the parts core's controllers,
// servers and routes are extended with.
package projects

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/issuelink"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectapi"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectconfig"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectlive"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmcp"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/commercial/internal/workspacetools"
	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/extension"
	"github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/ratelimit"
)

// Models are the projects' tables.
func Models() []any {
	return []any{
		&projectmodel.Project{},
		&projectmodel.ProjectMilestone{},
		&projectmodel.ProjectLink{},
		&projectmodel.ProjectWorkspace{},
		&projectmodel.Issue{},
		&projectmodel.IssueActivity{},
		&projectmodel.IssueLink{},
		&projectmodel.IssueBlocker{},
		&projectmodel.TeamIssueCounter{},
	}
}

// Edition is the projects, for an edition to register: name is the
// edition's.
func Edition(name string) extension.Edition {
	return extension.Edition{
		Name:   name,
		Models: Models(),
		Blocks: []string{projectconfig.Block},
		Check:  projectconfig.Check,
		Hooks:  projectrepo.Hooks(),
		Build:  Build,
	}
}

type (
	coreRepo    = base.Repository
	projectRepo = projectrepo.Repository
)

// repos is the core and projects repositories on one connection.
type repos struct {
	coreRepo
	projectRepo
}

// Build is the projects' parts on core. Off (projects.enabled false), the
// controllers refuse every change and the agents' tools are not listed; a
// trigger into a project is refused, and the links of messages are not
// copied.
func Build(c extension.Core) (extension.Parts, error) {
	cfg, err := projectconfig.Load(c.Config)
	if err != nil {
		return extension.Parts{}, err
	}
	repo := repos{c.Repo, projectrepo.New(c.DB)}
	parts := extension.Parts{
		Follower:     follower{c.PubSub},
		Triggers:     triggers{enabled: cfg.Enabled},
		TeamProjects: cfg.Enabled,
		IssueKeys:    true,
	}
	var bodies issue.Bodies
	if cfg.Enabled {
		links := issuelink.New(issuelink.Params{Repository: repo, PubSub: c.PubSub, IDGen: c.IDs, Origin: c.Origin, MaxLinksPerIssue: cfg.MaxLinksPerIssue})
		parts.Messages, bodies = links, links
	}
	parts.Serve = func(s extension.Services) extension.Served {
		limits := createLimits{projects: ratelimit.NewBudget(cfg.MaxCreatesPerMinute), issues: ratelimit.NewBudget(cfg.MaxCreatesPerMinute)}
		projects := project.New(project.Params{Repository: repo, IDGen: c.IDs, PubSub: c.PubSub, Limiter: limits, Origin: c.Origin,
			Caps: projectconfig.ProjectCaps(cfg)})
		issues := issue.New(issue.Params{Repository: repo, Agents: s.Agents, Tasks: s.Tasks, Bodies: bodies, IDGen: c.IDs, PubSub: c.PubSub,
			Limiter: limits, Origin: c.Origin, Caps: projectconfig.IssueCaps(cfg)})
		served := extension.Served{
			Targets: triggeredIssues{issues},
			Live:    projectlive.New(repo, c.Bus),
			API:     projectapi.Extension(projects, issues),
		}
		supervisor := projectmcp.Extension(projectmcp.Parts{Projects: projects, Issues: issues, Teams: s.Teams, EventIssues: issues})
		served.CoreMCP = supervisor
		if !cfg.Enabled {
			// Off, an event still lists the issues it created before.
			served.CoreMCP = func(h coremcp.Host) coremcp.Extension {
				return coremcp.Extension{EventIssues: supervisor(h).EventIssues}
			}
			return served
		}
		served.Workspace = func(ws *mcpctl.WorkspaceServer) {
			ws.Extend(workspacetools.Extension(ws, workspacetools.TeamParts{Projects: projects, Issues: issues, Shares: s.Teams}))
		}
		return served
	}
	return parts, nil
}

// createLimits are an account's budgets of projects and, apart, issues
// created in a minute.
type createLimits struct{ projects, issues *ratelimit.Budget }

func (l createLimits) AllowProject(userID int64) bool { return l.projects.Allow(userID) }
func (l createLimits) AllowIssue(userID int64) bool   { return l.issues.Allow(userID) }

// publisher carries the events of each change.
type publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// follower tells a team's open pages of what core's changes did to its
// issues and projects on the way.
type follower struct{ pubsub publisher }

// Follow collects the issues the repository's hooks work out again; tell
// tells their teams' members. Not counted by telemetry.
func (f follower) Follow(ctx context.Context) (context.Context, func(ctx context.Context, userID, teamID int64)) {
	ctx, touched := projectrepo.WithTouchedIssues(ctx)
	return ctx, func(ctx context.Context, userID, teamID int64) {
		for _, id := range touched.IDs() {
			f.publish(ctx, entity.CRUDEvent{Action: entity.ActionIssueSync, UserID: userID, TeamID: teamID,
				ResourceType: entity.ResourceTeamIssue, ResourceID: id})
		}
	}
}

// TeamPartsDropped tells the team's open project pages to read again after
// a change that may have taken parts off its projects, which sends no
// project event of its own.
func (f follower) TeamPartsDropped(ctx context.Context, userID, teamID int64) {
	f.publish(ctx, entity.CRUDEvent{Action: entity.ActionProjectPartsDrop, UserID: userID, TeamID: teamID, ResourceType: entity.ResourceTeamProject})
}

func (f follower) publish(ctx context.Context, e entity.CRUDEvent) {
	e.Actor, e.Origin = entity.ActorHuman, entity.GetOrigin(ctx)
	if e.Origin == entity.OriginInvalid {
		e.Origin = entity.OriginAPI
	}
	_, _ = f.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: e})
}

// triggers checks a trigger into a team's project: never also into a
// workspace, and emitting no event on completion, since events belong to
// one account and the member who picks the issue up may be someone else.
// Whether the user is in the project's team, and it is not archived, the
// repository checks as it saves.
type triggers struct{ enabled bool }

func (t triggers) Check(_ context.Context, tr model.EventTrigger) error {
	switch {
	case (tr.WorkspaceID == 0) == (tr.ProjectID == 0):
		return &entity.TeamError{Kind: entity.TeamInvalid, Message: "a trigger creates a task in a workspace or an issue in a project: name one of them"}
	case !t.enabled:
		return &entity.TeamError{Kind: entity.TeamForbidden, Message: "projects are turned off on this server"}
	case tr.EmitEventID != 0:
		return &entity.TeamError{Kind: entity.TeamInvalid, Message: "a trigger into a project emits no event on completion"}
	}
	return nil
}

// Err names an archived project; a project the user cannot see is
// ErrNotFound as it came.
func (triggers) Err(err error) error {
	if errors.Is(err, projectrepo.ErrProjectArchived) {
		return &entity.TeamError{Kind: entity.TeamConflict, Message: "the project is archived: unarchive it first"}
	}
	return err
}

// triggeredIssues creates a trigger's issue in its project, as its owner,
// with the event's id in its trigger id as a triggered task has. An archived
// project, or one whose team the owner left, is refused.
type triggeredIssues struct {
	issues interface {
		CreateTriggeredIssue(ctx context.Context, req projectentity.TriggeredIssueRequest) (projectentity.Issue, error)
	}
}

func (t triggeredIssues) CreateTriggered(ctx context.Context, tr model.EventTrigger, title, body string) error {
	_, err := t.issues.CreateTriggeredIssue(ctx, projectentity.TriggeredIssueRequest{
		UserID: tr.UserID, ProjectID: tr.ProjectID, TriggerID: tr.EventID, Title: title, Description: body,
	})
	return err
}
