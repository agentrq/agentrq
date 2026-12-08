// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectlive

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// A change to a team's project reaches every member of the team with their
// stream open, tagged with the team, and nobody else: created, deleted, or
// updated for anything else, its milestones, links and workspaces
// included.
func TestPublishTeamProjectChange(t *testing.T) {
	const team, alice, bob, eve = int64(11), int64(1), int64(2), int64(3)
	repo := &fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: alice}}, {TeamMember: model.TeamMember{UserID: bob}}}}
	bus := eventbus.New()
	if !publishTeamProjectChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamProject, TeamID: team}) || len(repo.asked) != 0 {
		t.Errorf("with no stream open the change was not handled, or the team was read (%v)", repo.asked)
	}
	a := bus.Subscribe(0, monoflake.ID(alice).String())
	e := bus.Subscribe(0, monoflake.ID(eve).String())
	for action, want := range map[entity.Action]string{
		entity.ActionProjectCreate: "team.project.created", entity.ActionProjectDelete: "team.project.deleted",
		entity.ActionProjectUpdate: "team.project.updated", entity.ActionProjectMilestoneCreate: "team.project.updated",
		entity.ActionProjectLinkAdd: "team.project.updated", entity.ActionProjectWorkspaceRemove: "team.project.updated",
	} {
		if !publishTeamProjectChange(context.Background(), repo, bus, entity.CRUDEvent{Action: action, ResourceType: entity.ResourceTeamProject, ResourceID: 50, TeamID: team}) {
			t.Fatalf("%v was not handled", action)
		}
		var got struct {
			Type    string            `json:"type"`
			TeamID  string            `json:"teamId"`
			Payload map[string]string `json:"payload"`
		}
		line := <-a
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
			t.Fatal(err)
		}
		if got.Type != want || got.TeamID != monoflake.ID(team).String() || got.Payload["id"] != monoflake.ID(50).String() || got.Payload["action"] != action.String() {
			t.Errorf("%v was sent as %+v, want %s for team %d", action, got, want, team)
		}
	}
	select {
	case line := <-e:
		t.Errorf("someone outside the team was sent %s", line)
	default:
	}
	repo.err = errors.New("db down")
	if !publishTeamProjectChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamProject, TeamID: team}) {
		t.Error("a failed member list was not handled")
	}
	if publishTeamProjectChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeam}) {
		t.Error("a team's event was taken for a project's")
	}
}

// A team change naming no project, one that may have taken parts off any of
// them, goes to the team without an id, so every open project page of the
// team reads again.
func TestPublishTeamProjectChange_NamingNoProject(t *testing.T) {
	const team, alice = int64(11), int64(1)
	repo := &fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: alice}}}}
	bus := eventbus.New()
	a := bus.Subscribe(0, monoflake.ID(alice).String())
	if !publishTeamProjectChange(context.Background(), repo, bus, entity.CRUDEvent{Action: entity.ActionProjectPartsDrop, ResourceType: entity.ResourceTeamProject, TeamID: team}) {
		t.Fatal("the change was not handled")
	}
	got := streamed(t, <-a)
	if _, named := got.Payload["id"]; got.Type != "team.project.updated" || named || got.Payload["action"] != "project_parts_drop" || got.TeamID != monoflake.ID(team).String() {
		t.Errorf("it was sent as %+v, want team.project.updated naming no project", got)
	}
}

type fakeOwnerTeams struct {
	fakeTeamMembers
	teams    []base.TeamWithCount
	teamsErr error
	teamsOf  []int64
}

func (f *fakeOwnerTeams) ListTeamsForUser(_ context.Context, userID int64) ([]base.TeamWithCount, error) {
	f.teamsOf = append(f.teamsOf, userID)
	return f.teams, f.teamsErr
}

type streamedEvent struct {
	Type    string            `json:"type"`
	TeamID  string            `json:"teamId"`
	Payload map[string]string `json:"payload"`
}

func streamed(t *testing.T, line []byte) streamedEvent {
	t.Helper()
	var got streamedEvent
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// A workspace archived, renamed or deleted, or a doc deleted, may change the
// projects of every team its owner is in, and the shares that named the
// teams can be gone with it: each of those teams' open project pages hear
// of it. Anything else of a workspace or a doc reads no team.
func TestPublishOwnerTeamsProjectChange(t *testing.T) {
	const owner, bob, teamA, teamB = int64(7), int64(2), int64(11), int64(12)
	newRepo := func() *fakeOwnerTeams {
		return &fakeOwnerTeams{
			fakeTeamMembers: fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: bob}}}},
			teams:           []base.TeamWithCount{{Team: model.Team{ID: teamA}}, {Team: model.Team{ID: teamB}}},
		}
	}
	ctx := context.Background()

	idle := newRepo()
	publishOwnerTeamsProjectChange(ctx, idle, eventbus.New(), entity.CRUDEvent{Action: entity.ActionWorkspaceUpdate, ResourceType: entity.ResourceWorkspace, UserID: owner})
	if len(idle.teamsOf) != 0 {
		t.Error("the owner's teams were read with no stream open")
	}

	for _, ev := range []entity.CRUDEvent{
		{Action: entity.ActionWorkspaceUpdate, ResourceType: entity.ResourceWorkspace},
		{Action: entity.ActionWorkspaceDelete, ResourceType: entity.ResourceWorkspace},
		{Action: entity.ActionPanoDelete, ResourceType: entity.ResourcePano},
	} {
		ev.UserID, ev.ResourceID = owner, 9
		repo, bus := newRepo(), eventbus.New()
		b := bus.Subscribe(0, monoflake.ID(bob).String())
		livestream.ForwardCRUDEvent(ctx, &ownerTeamsRepo{fakeOwnerTeams: repo}, nil, bus, ev, New(noIssues{repo}, bus))
		if len(repo.teamsOf) != 1 || repo.teamsOf[0] != owner {
			t.Errorf("%v read the teams of %v, want the owner's", ev.Action, repo.teamsOf)
		}
		for _, team := range []int64{teamA, teamB} {
			got := streamed(t, <-b)
			if _, named := got.Payload["id"]; got.Type != "team.project.updated" || named || got.TeamID != monoflake.ID(team).String() || got.Payload["action"] != ev.Action.String() {
				t.Errorf("%v reached team %d as %+v", ev.Action, team, got)
			}
		}
	}

	for _, ev := range []entity.CRUDEvent{
		{Action: entity.ActionWorkspaceCreate, ResourceType: entity.ResourceWorkspace},
		{Action: entity.ActionPanoUpdate, ResourceType: entity.ResourcePano},
		{Action: entity.ActionWorkspaceDelete, ResourceType: entity.ResourceTask},
	} {
		repo, bus := newRepo(), eventbus.New()
		bus.Subscribe(0, monoflake.ID(bob).String())
		publishOwnerTeamsProjectChange(ctx, repo, bus, ev)
		if len(repo.teamsOf) != 0 {
			t.Errorf("%v of resource %v read the owner's teams", ev.Action, ev.ResourceType)
		}
	}

	failing, bus := newRepo(), eventbus.New()
	failing.teamsErr = errors.New("db down")
	b := bus.Subscribe(0, monoflake.ID(bob).String())
	publishOwnerTeamsProjectChange(ctx, failing, bus, entity.CRUDEvent{Action: entity.ActionPanoDelete, ResourceType: entity.ResourcePano, UserID: owner})
	failing.teamsErr, failing.err = nil, errors.New("db down")
	publishOwnerTeamsProjectChange(ctx, failing, bus, entity.CRUDEvent{Action: entity.ActionPanoDelete, ResourceType: entity.ResourcePano, UserID: owner})
	select {
	case line := <-b:
		t.Errorf("a failed read still sent %s", line)
	default:
	}
}

// ownerTeamsRepo is a repository that answers only the team reads.
type ownerTeamsRepo struct {
	base.Repository
	*fakeOwnerTeams
}

func (r *ownerTeamsRepo) ListTeamMembers(ctx context.Context, teamID int64) ([]base.TeamMemberWithUser, error) {
	return r.fakeOwnerTeams.ListTeamMembers(ctx, teamID)
}

func (r *ownerTeamsRepo) ListTeamsForUser(ctx context.Context, userID int64) ([]base.TeamWithCount, error) {
	return r.fakeOwnerTeams.ListTeamsForUser(ctx, userID)
}

// ForwardCRUDEvent hands a project change to the team and looks up no
// workspace, which a project's change (workspace 0) does not have.
func TestForwardCRUDEvent_TeamProjectNeedsNoWorkspace(t *testing.T) {
	const team, bob = int64(11), int64(2)
	repo := &fakeOwnerTeams{fakeTeamMembers: fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: bob}}}}}
	bus := eventbus.New()
	b := bus.Subscribe(0, monoflake.ID(bob).String())
	// The embedded nil repository panics on any read but the team's.
	livestream.ForwardCRUDEvent(context.Background(), &ownerTeamsRepo{fakeOwnerTeams: repo}, nil, bus, entity.CRUDEvent{Action: entity.ActionProjectPartsDrop, ResourceType: entity.ResourceTeamProject, TeamID: team},
		New(noIssues{repo}, bus))
	if got := streamed(t, <-b); got.Type != "team.project.updated" {
		t.Errorf("the team got %+v", got)
	}
}
