// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package livestream

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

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
