// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectlive

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// fakeIssueTeams names issues' teams, or fails to.
type fakeIssueTeams struct {
	fakeTeamMembers
	issues  []projectmodel.Issue
	listErr error
}

func (f *fakeIssueTeams) ListIssueTeams(context.Context, []int64) ([]projectmodel.Issue, error) {
	return f.issues, f.listErr
}

// A change to a team's issue reaches every member of its team with their
// stream open, and nobody else: created, deleted, or updated for anything
// else. A clean-up's event, which names no team, goes to the issue's.
func TestPublishTeamIssueChange(t *testing.T) {
	const team, alice, eve = int64(11), int64(1), int64(3)
	repo := &fakeIssueTeams{fakeTeamMembers: fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: alice}}}},
		issues: []projectmodel.Issue{{ID: 60, TeamID: team}}}
	bus := eventbus.New()
	if !publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamIssue, ResourceID: 50, TeamID: team}) || len(repo.asked) != 0 {
		t.Errorf("with no stream open the change was not handled, or the team was read (%v)", repo.asked)
	}
	a := bus.Subscribe(0, monoflake.ID(alice).String())
	e := bus.Subscribe(0, monoflake.ID(eve).String())
	for action, want := range map[entity.Action]string{
		entity.ActionIssueCreate: "team.issue.created", entity.ActionIssueDelete: "team.issue.deleted",
		entity.ActionIssueUpdate: "team.issue.updated", entity.ActionIssueWorkOn: "team.issue.updated",
	} {
		if !publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{Action: action, ResourceType: entity.ResourceTeamIssue, ResourceID: 50, TeamID: team}) {
			t.Fatalf("%v was not handled", action)
		}
		es := drain(t, a)
		if len(es) != 1 || es[0].Type != want || es[0].TeamID != monoflake.ID(team).String() || es[0].Payload["id"] != monoflake.ID(50).String() || es[0].Payload["action"] != action.String() {
			t.Errorf("%v was sent as %+v, want one %s for team %d", action, es, want, team)
		}
	}
	publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{Action: entity.ActionIssueSync, ResourceType: entity.ResourceTeamIssue, ResourceID: 60})
	if es := drain(t, a); len(es) != 1 || es[0].Type != "team.issue.updated" || es[0].TeamID != monoflake.ID(team).String() || es[0].Payload["id"] != monoflake.ID(60).String() {
		t.Errorf("a clean-up's event was sent as %+v, want team.issue.updated for the issue's team", es)
	}
	if es := drain(t, e); len(es) != 0 {
		t.Errorf("someone outside the team was sent %+v", es)
	}

	if !publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamIssue, TeamID: team}) || len(drain(t, a)) != 0 {
		t.Error("an event naming no issue was sent, or not handled")
	}
	repo.err = errors.New("db down")
	if !publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamIssue, ResourceID: 50, TeamID: team}) {
		t.Error("a failed member list was not handled")
	}
	publishIssueUpdates(context.Background(), repo, bus, []int64{60})
	repo.listErr = errors.New("db down")
	publishIssueUpdates(context.Background(), repo, bus, []int64{60})
	if es := drain(t, a); len(es) != 0 {
		t.Errorf("failed reads sent %+v", es)
	}
	if publishTeamIssueChange(context.Background(), repo, bus, entity.CRUDEvent{ResourceType: entity.ResourceTeamProject}) {
		t.Error("a project's event was taken for an issue's")
	}
}

// Two issues of one team read the team's members once.
func TestPublishIssueUpdates_ReadsATeamOnce(t *testing.T) {
	repo := &fakeIssueTeams{fakeTeamMembers: fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: 1}}}},
		issues: []projectmodel.Issue{{ID: 60, TeamID: 11}, {ID: 61, TeamID: 11}}}
	bus := eventbus.New()
	publishIssueUpdates(context.Background(), repo, bus, nil)
	a := bus.Subscribe(0, monoflake.ID(1).String())
	publishIssueUpdates(context.Background(), repo, bus, []int64{60, 61})
	if es := drain(t, a); len(es) != 2 || len(repo.asked) != 1 {
		t.Errorf("sent %+v reading teams %v, want two events from one read", es, repo.asked)
	}
}

// A task's event also tells its issue's team the issue followed it.
func TestForwardCRUDEvent_TheIssueFollowsItsTask(t *testing.T) {
	for name, db := range teamStreamDBs(t) {
		t.Run(name, func(t *testing.T) {
			if err := db.AutoMigrate(&model.User{}, &model.Workspace{}, &model.Task{}, &model.Message{}, &model.ToolCall{}, &model.TaskPlan{}, &model.TaskAgentSession{},
				&model.Team{}, &model.TeamMember{}, &model.WorkspaceShare{}, &projectmodel.Issue{}); err != nil {
				t.Fatal(err)
			}
			for _, row := range []any{
				&model.User{ID: 1, Name: "Alice", Email: "a@x"}, &model.User{ID: 2, Name: "Bob", Email: "b@x"},
				&model.Workspace{ID: 100, UserID: 1, Name: "backend"},
				&model.Team{ID: 10, Name: "core"},
				&model.TeamMember{ID: 11, TeamID: 10, UserID: 1}, &model.TeamMember{ID: 12, TeamID: 10, UserID: 2},
				&projectmodel.Issue{ID: 500, TeamID: 10, Number: 1, ProjectID: 7, Title: "Fix it", TitleKey: "fix it", TaskID: 1000},
				&model.Task{ID: 1000, WorkspaceID: 100, UserID: 1, Title: "ENG-1: Fix it", Status: "ongoing", IssueID: 500},
			} {
				if err := db.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			bus := eventbus.New()
			bob := bus.Subscribe(0, monoflake.ID(2).String())
			conn := sqliteConn{db: db}
			repo := liveRepo{base.New(conn), projectrepo.New(conn)}
			livestream.ForwardCRUDEvent(context.Background(), repo, nil, bus, entity.CRUDEvent{
				WorkspaceID: 100, UserID: 1, ResourceType: entity.ResourceTask, Action: entity.ActionTaskUpdate, ResourceID: 1000,
			}, New(repo, bus))
			es := drain(t, bob)
			if len(es) != 1 || es[0].Type != "team.issue.updated" || es[0].Payload["id"] != monoflake.ID(500).String() {
				t.Errorf("Bob got %+v, want the issue updated", es)
			}
		})
	}
}
