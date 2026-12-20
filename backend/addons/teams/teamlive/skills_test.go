// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

type fakeTeamMembers struct {
	members []teamrepo.TeamMemberWithUser
	err     error
	asked   []int64
}

func (f *fakeTeamMembers) ListTeamMembers(_ context.Context, teamID int64) ([]teamrepo.TeamMemberWithUser, error) {
	f.asked = append(f.asked, teamID)
	return f.members, f.err
}

func (f *fakeTeamMembers) ListTeamReaders(context.Context, int64) ([]teamrepo.TeamReader, error) {
	return nil, nil
}

func (f *fakeTeamMembers) TeamWorkspaceInfo(context.Context, int64) (teamrepo.TeamWorkspaceRow, error) {
	return teamrepo.TeamWorkspaceRow{}, nil
}

// A change to a team skill reaches every member of the team with their
// stream open, tagged with the team, and nobody else; any other event is
// left alone.
func TestSkillChanged(t *testing.T) {
	const team, alice, bob, eve = int64(11), int64(1), int64(2), int64(3)
	repo := &fakeTeamMembers{members: []teamrepo.TeamMemberWithUser{{TeamMember: teammodel.TeamMember{UserID: alice}}, {TeamMember: teammodel.TeamMember{UserID: bob}}}}
	p := newPages()
	live := p.live(nil)
	SkillChanged(context.Background(), repo, live, teamentity.CountTeamSkillCreate, team, 50)
	if len(repo.asked) != 0 {
		t.Errorf("with no stream open the team was read (%v)", repo.asked)
	}
	p.opens(alice, eve)
	for action, want := range map[string]string{
		teamentity.CountTeamSkillCreate: "team.skill.created", teamentity.CountTeamSkillDelete: "team.skill.deleted",
		teamentity.CountTeamSkillGive: "team.skill.given", teamentity.CountTeamSkillOptIn: "team.skill.optedIn",
		teamentity.CountTeamSkillOptOut: "team.skill.optedOut",
	} {
		SkillChanged(context.Background(), repo, live, action, team, 50)
		got := p.drain(t, alice)
		if len(got) != 1 || got[0].Type != want || got[0].TeamID != monoflake.ID(team).String() || got[0].Payload["id"] != monoflake.ID(50).String() {
			t.Errorf("%v was sent as %+v, want %s for team %d", action, got, want, team)
		}
	}
	if got := p.drain(t, eve); len(got) != 0 {
		t.Errorf("someone outside the team was sent %v", got)
	}
	repo.err = errors.New("db down")
	SkillChanged(context.Background(), repo, live, teamentity.CountTeamSkillCreate, team, 50)
	if got := len(repo.asked); got != 6 {
		t.Errorf("the team was read %d times, want 6", got)
	}
	if got := p.drain(t, alice); len(got) != 0 {
		t.Errorf("a failed member list sent %v", got)
	}
	SkillChanged(context.Background(), repo, live, teamentity.CountTeamSkillAdd, team, 50)
	if got := len(repo.asked); got != 6 {
		t.Error("an action that is no team skill's change was told")
	}
}
