// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package projectlive puts the changes to a team's projects and issues on the
// open pages' streams, as the live stream's publisher.
package projectlive

import (
	"context"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// teamEventPrefix is the prefix of every event sent to a team's members.
const teamEventPrefix = "team."

// Repo is what the publisher reads: the teams from core, the issues' teams
// from the projects repository.
type Repo interface {
	ownerTeams
	ListIssueTeams(ctx context.Context, issueIDs []int64) ([]projectmodel.Issue, error)
}

// Publisher is the live stream's publisher for projects and issues.
type Publisher struct {
	repo Repo
	bus  *eventbus.Bus
}

// New is the publisher reading repo and sending on bus.
func New(repo Repo, bus *eventbus.Bus) *Publisher {
	return &Publisher{repo: repo, bus: bus}
}

// Publish sends a project or issue change, and claims it; a workspace or
// Pano change it also sends to the owner's teams, and leaves to core.
func (p *Publisher) Publish(ctx context.Context, ev entity.CRUDEvent) bool {
	if publishTeamProjectChange(ctx, p.repo, p.bus, ev) || publishTeamIssueChange(ctx, p.repo, p.bus, ev) {
		return true
	}
	publishOwnerTeamsProjectChange(ctx, p.repo, p.bus, ev)
	return false
}

// TaskPublished sends the issue a task works on, which followed it in the
// change's transaction.
func (p *Publisher) TaskPublished(ctx context.Context, t model.Task) {
	if t.IssueID != 0 {
		publishIssueUpdates(ctx, p.repo, p.bus, []int64{t.IssueID})
	}
}

// teamMembers is the part of the repository that lists a team.
type teamMembers interface {
	ListTeamMembers(ctx context.Context, teamID int64) ([]base.TeamMemberWithUser, error)
}

// teamProjectEvents name the event a project change is sent as, after the
// team prefix; any other change to a project, its milestones, links or
// workspaces, is "project.updated".
var teamProjectEvents = map[entity.Action]string{
	entity.ActionProjectCreate: "project.created",
	entity.ActionProjectDelete: "project.deleted",
}

// publishTeamProjectChange tells every member of the team with their
// account stream open that one of its projects changed, so an open
// Projects page or project page reads it again. A change naming no project,
// one that may have taken parts off any of them, is sent without an id, which
// every open project page of the team reads again for.
func publishTeamProjectChange(ctx context.Context, repo teamMembers, bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceTeamProject {
		return false
	}
	name, ok := teamProjectEvents[ev.Action]
	if !ok {
		name = "project.updated"
	}
	payload := map[string]string{"action": ev.Action.String()}
	if ev.ResourceID != 0 {
		payload["id"] = monoflake.ID(ev.ResourceID).String()
	}
	sendToTeam(ctx, repo, bus, ev.TeamID, eventbus.Event{Type: teamEventPrefix + name, TeamID: monoflake.ID(ev.TeamID).String(), Payload: payload})
	return true
}

// sendToTeam puts evt on the stream of every member of the team with theirs
// open, reading the team only when someone has one open.
func sendToTeam(ctx context.Context, repo teamMembers, bus *eventbus.Bus, teamID int64, evt eventbus.Event) {
	if !bus.AnyUserSubscribed() {
		return
	}
	members, err := repo.ListTeamMembers(ctx, teamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", teamID).Msg("[teams] failed to list a team's members for a project change")
		return
	}
	for _, m := range members {
		if userID := monoflake.ID(m.UserID).String(); bus.UserSubscribed(userID) {
			bus.Publish(0, userID, evt)
		}
	}
}

// ownerTeams is the part of the repository that lists an account's teams
// and their members.
type ownerTeams interface {
	teamMembers
	ListTeamsForUser(ctx context.Context, userID int64) ([]base.TeamWithCount, error)
}

// publishOwnerTeamsProjectChange tells the teams of a workspace's or a doc's
// owner that their projects may have changed: an archive or delete takes the
// workspace or the doc off every project, a rename shows on them, and the
// shares that named the teams may already be gone with it.
func publishOwnerTeamsProjectChange(ctx context.Context, repo ownerTeams, bus *eventbus.Bus, ev entity.CRUDEvent) {
	switch {
	case ev.ResourceType == entity.ResourceWorkspace && (ev.Action == entity.ActionWorkspaceUpdate || ev.Action == entity.ActionWorkspaceDelete):
	case ev.ResourceType == entity.ResourcePano && ev.Action == entity.ActionPanoDelete:
	default:
		return
	}
	if !bus.AnyUserSubscribed() {
		return
	}
	teams, err := repo.ListTeamsForUser(ctx, ev.UserID)
	if err != nil {
		zlog.Warn().Err(err).Int64("user", ev.UserID).Msg("[teams] failed to list an owner's teams for a project change")
		return
	}
	for _, t := range teams {
		teamID := monoflake.ID(t.ID).String()
		sendToTeam(ctx, repo, bus, t.ID, eventbus.Event{Type: teamEventPrefix + "project.updated", TeamID: teamID,
			Payload: map[string]string{"action": ev.Action.String()}})
	}
}

// teamIssueEvents name the event an issue change is sent as, after the team
// prefix; any other change to an issue is "issue.updated".
var teamIssueEvents = map[entity.Action]string{
	entity.ActionIssueCreate:    "issue.created",
	entity.ActionIssueTriggered: "issue.created",
	entity.ActionIssueDelete:    "issue.deleted",
}

// publishTeamIssueChange tells every member of the team with their account
// stream open that one of its issues changed, so an open board, list or
// issue page reads it again. A clean-up's event that names no team is sent
// to the issue's, by publishIssueUpdates.
func publishTeamIssueChange(ctx context.Context, repo issueTeams, bus *eventbus.Bus, ev entity.CRUDEvent) bool {
	if ev.ResourceType != entity.ResourceTeamIssue {
		return false
	}
	if ev.ResourceID == 0 || !bus.AnyUserSubscribed() {
		return true
	}
	if ev.TeamID == 0 {
		publishIssueUpdates(ctx, repo, bus, []int64{ev.ResourceID})
		return true
	}
	members, err := repo.ListTeamMembers(ctx, ev.TeamID)
	if err != nil {
		zlog.Warn().Err(err).Int64("team", ev.TeamID).Msg("[teams] failed to list a team's members for an issue change")
		return true
	}
	name, ok := teamIssueEvents[ev.Action]
	if !ok {
		name = "issue.updated"
	}
	publishToMembers(bus, members, eventbus.Event{Type: teamEventPrefix + name, TeamID: monoflake.ID(ev.TeamID).String(),
		Payload: map[string]string{"id": monoflake.ID(ev.ResourceID).String(), "action": ev.Action.String()}})
	return true
}

// issueTeams is the part of the repository that names issues' teams.
type issueTeams interface {
	teamMembers
	ListIssueTeams(ctx context.Context, issueIDs []int64) ([]projectmodel.Issue, error)
}

// publishIssueUpdates sends team.issue.updated for each issue to every
// member of its team with their account stream open: an issue that moved
// with its task, or that a clean-up worked out again. An issue gone since is
// left out.
func publishIssueUpdates(ctx context.Context, repo issueTeams, bus *eventbus.Bus, issueIDs []int64) {
	if len(issueIDs) == 0 || !bus.AnyUserSubscribed() {
		return
	}
	rows, err := repo.ListIssueTeams(ctx, issueIDs)
	if err != nil {
		zlog.Warn().Err(err).Msg("[teams] failed to read the teams of changed issues")
		return
	}
	members := map[int64][]base.TeamMemberWithUser{}
	for _, iss := range rows {
		ms, ok := members[iss.TeamID]
		if !ok {
			if ms, err = repo.ListTeamMembers(ctx, iss.TeamID); err != nil {
				zlog.Warn().Err(err).Int64("team", iss.TeamID).Msg("[teams] failed to list a team's members for an issue change")
				continue
			}
			members[iss.TeamID] = ms
		}
		publishToMembers(bus, ms, eventbus.Event{Type: teamEventPrefix + "issue.updated", TeamID: monoflake.ID(iss.TeamID).String(),
			Payload: map[string]string{"id": monoflake.ID(iss.ID).String(), "action": entity.ActionIssueUpdate.String()}})
	}
}

// publishToMembers puts evt on the stream of each member who has one open.
func publishToMembers(bus *eventbus.Bus, members []base.TeamMemberWithUser, evt eventbus.Event) {
	for _, m := range members {
		if userID := monoflake.ID(m.UserID).String(); bus.UserSubscribed(userID) {
			bus.Publish(0, userID, evt)
		}
	}
}
