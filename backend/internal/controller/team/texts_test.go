// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"errors"
	"fmt"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A team workspace starts with its first sharer's mission and note; any
// member reads and sets them, or copies them from a member's workspace
// shared into it, and each share chooses whether its agent gets them.
func TestATeamWorkspacesMissionAndNote(t *testing.T) {
	each(t, func(f *fixture) {
		f.db.Create(&model.Workspace{ID: 700, UserID: alice, Name: "api", Description: "Alice's mission.", SelfLearningLoopNote: "Alice's note."})
		f.db.Create(&model.Workspace{ID: 701, UserID: bob, Name: "api", Description: "Bob's mission.", SelfLearningLoopNote: "Bob's note."})
		s := must(f.c.ShareWorkspace(f.ctx, f.ch(alice), 700, entity.SharedParts{Tasks: true, TeamMission: true}))
		if !s.TeamMission || s.TeamSelfLearningNote {
			t.Errorf("the share reads %+v, want the team's mission and its own note", s.SharedParts)
		}
		if got := lastDetails(f); got != `{"autoOptInSkills":"off","memory":"off","tasks":"on","teamMission":"on","teamSelfLearningNote":"off","workspaceName":"api"}` {
			t.Errorf("the share recorded %s", got)
		}
		must(f.c.ShareWorkspace(f.ctx, f.ch(bob), 701, allParts))
		var tw model.TeamWorkspace
		f.db.Where("team_id = ?", f.team).First(&tw)

		got, err := f.c.GetTeamWorkspaceTexts(f.ctx, carol, f.team, tw.ID)
		if err != nil || got.Mission != "Alice's mission." || got.SelfLearningLoopNote != "Alice's note." || got.Name != "api" || got.TeamID != f.team || got.TeamWorkspaceID != tw.ID {
			t.Errorf("Carol reads %+v (%v), want Alice's texts, the first sharer's", got, err)
		}
		expectNotFound(t, "Dave reading", errOf(f.c.GetTeamWorkspaceTexts(f.ctx, dave, f.team, tw.ID)))

		before := f.version(f.team)
		set, err := f.c.SetTeamWorkspaceTexts(f.ctx, f.ch(carol), entity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID, Mission: "Ship.", SelfLearningLoopNote: "Learn."})
		if err != nil || set.Mission != "Ship." || set.SelfLearningLoopNote != "Learn." || set.Version != before+1 {
			t.Errorf("Carol setting the texts answered %+v (%v)", set, err)
		}
		if got := f.activities(f.team)[0]; got != fmt.Sprintf("teamWorkspace.textsChanged %d", carol) || lastDetails(f) != `{"name":"api"}` {
			t.Errorf("the change recorded %q %s", got, lastDetails(f))
		}
		if acts := f.events.actions(); acts[len(acts)-1] != "team_workspace_texts_save:0" {
			t.Errorf("the change published %v", acts)
		}
		set, err = f.c.SetTeamWorkspaceTexts(f.ctx, f.ch(alice), entity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID, FromWorkspaceID: 701})
		if err != nil || set.Mission != "Bob's mission." || set.SelfLearningLoopNote != "Bob's note." {
			t.Errorf("copying Bob's texts answered %+v (%v)", set, err)
		}
		expectConflict(t, "a change from a replaced version", errOf(f.c.SetTeamWorkspaceTexts(f.ctx, f.stale(alice), entity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID})), f.version(f.team))
		expectNotFound(t, "Dave setting", errOf(f.c.SetTeamWorkspaceTexts(f.ctx, f.ch(dave), entity.SetTeamWorkspaceTexts{TeamWorkspaceID: tw.ID})))
	})
}

// lastDetails is the details of the team's newest activity.
func lastDetails(f *fixture) string {
	var a model.TeamManagementActivity
	f.db.Where("team_id = ?", f.team).Order("created_at DESC, id DESC").First(&a)
	return a.Details
}

// A share refused for another team's mission or note in use is the person's
// bad value, naming that team.
func TestAnotherTeamsTextInUseIsInvalid(t *testing.T) {
	for note, want := range map[bool]string{
		false: "this workspace already uses the team mission of core: turn it off there first",
		true:  "this workspace already uses the team self-learning strategy of core: turn it off there first",
	} {
		var te *entity.TeamError
		err := fromRepo(fmt.Errorf("share: %w", &base.TeamTextInUse{TeamName: "core", Note: note}))
		if !errors.As(err, &te) || te.Kind != entity.TeamInvalid || te.Message != want {
			t.Errorf("note %v answered %v", note, err)
		}
	}
}
