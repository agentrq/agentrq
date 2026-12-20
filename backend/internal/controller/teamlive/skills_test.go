// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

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

type fakeTeamMembers struct {
	members []base.TeamMemberWithUser
	err     error
	asked   []int64
}

func (f *fakeTeamMembers) ListTeamMembers(_ context.Context, teamID int64) ([]base.TeamMemberWithUser, error) {
	f.asked = append(f.asked, teamID)
	return f.members, f.err
}

func (f *fakeTeamMembers) ListTeamReaders(context.Context, int64) ([]base.TeamReader, error) {
	return nil, nil
}

func (f *fakeTeamMembers) TeamWorkspaceInfo(context.Context, int64) (base.TeamWorkspaceRow, error) {
	return base.TeamWorkspaceRow{}, nil
}

// A change to a team skill reaches every member of the team with their
// stream open, tagged with the team, and nobody else; any other event is
// left alone.
func TestSkillChanged(t *testing.T) {
	const team, alice, bob, eve = int64(11), int64(1), int64(2), int64(3)
	repo := &fakeTeamMembers{members: []base.TeamMemberWithUser{{TeamMember: model.TeamMember{UserID: alice}}, {TeamMember: model.TeamMember{UserID: bob}}}}
	bus := eventbus.New()
	live := busLive(bus, nil)
	SkillChanged(context.Background(), repo, live, entity.CRUDEvent{ResourceType: entity.ResourceTeamSkill, TeamID: team})
	if len(repo.asked) != 0 {
		t.Errorf("with no stream open the team was read (%v)", repo.asked)
	}
	a := bus.Subscribe(0, monoflake.ID(alice).String())
	e := bus.Subscribe(0, monoflake.ID(eve).String())
	for action, want := range map[entity.Action]string{
		entity.ActionTeamSkillCreate: "team.skill.created", entity.ActionTeamSkillDelete: "team.skill.deleted",
		entity.ActionTeamSkillGive: "team.skill.given", entity.ActionTeamSkillOptIn: "team.skill.optedIn",
		entity.ActionTeamSkillOptOut: "team.skill.optedOut",
	} {
		SkillChanged(context.Background(), repo, live, entity.CRUDEvent{Action: action, ResourceType: entity.ResourceTeamSkill, ResourceID: 50, TeamID: team})
		var got struct {
			Type    string            `json:"type"`
			TeamID  string            `json:"teamId"`
			Payload map[string]string `json:"payload"`
		}
		line := <-a
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(line), "data: "))), &got); err != nil {
			t.Fatal(err)
		}
		if got.Type != want || got.TeamID != monoflake.ID(team).String() || got.Payload["id"] != monoflake.ID(50).String() {
			t.Errorf("%v was sent as %+v, want %s for team %d", action, got, want, team)
		}
	}
	select {
	case line := <-e:
		t.Errorf("someone outside the team was sent %s", line)
	default:
	}
	repo.err = errors.New("db down")
	SkillChanged(context.Background(), repo, live, entity.CRUDEvent{ResourceType: entity.ResourceTeamSkill, TeamID: team})
	if got := len(repo.asked); got != 6 {
		t.Errorf("the team was read %d times, want 6", got)
	}
	select {
	case line := <-a:
		t.Errorf("a failed member list sent %s", line)
	default:
	}
	SkillChanged(context.Background(), repo, live, entity.CRUDEvent{ResourceType: entity.ResourceSkill})
	if got := len(repo.asked); got != 6 {
		t.Error("an account skill's event was taken for a team skill's")
	}
}
