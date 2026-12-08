// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"errors"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// A team's issue key is three capital letters, set once by any member, and
// read with the team, beside whether the server turns projects on.
func TestTheIssueKeyIsSetOnce(t *testing.T) {
	each(t, func(f *fixture) {
		var te *entity.TeamError
		for _, bad := range []string{"", "eng", "EN", "ENGG", "E1G"} {
			if _, err := f.c.SetIssueKey(f.ctx, f.ch(alice), bad); !errors.As(err, &te) || te.Kind != entity.TeamInvalid {
				t.Errorf("%q: %v, want it refused", bad, err)
			}
		}
		if _, err := f.c.SetIssueKey(f.ctx, f.ch(dave), "ENG"); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("someone outside the team: %v", err)
		}
		before := f.version(f.team)
		team, err := f.c.SetIssueKey(f.ctx, f.ch(bob), "ENG")
		if err != nil || team.IssueKey != "ENG" || team.Version != before+1 || team.ProjectsEnabled || !team.IssueKeys {
			t.Fatalf("SetIssueKey = %+v, %v", team, err)
		}
		if acts := strings.Join(f.events.actions(), " "); !strings.HasSuffix(acts, "team_issue_key_set:0") {
			t.Errorf("published %s", acts)
		}
		if _, err := f.c.SetIssueKey(f.ctx, f.ch(alice), "OPS"); !errors.As(err, &te) || te.Kind != entity.TeamConflict {
			t.Errorf("another key: %v", err)
		}
		if got := must(f.c.GetTeam(f.ctx, carol, f.team)); got.IssueKey != "ENG" {
			t.Errorf("the team reads key %q", got.IssueKey)
		}
		f.c.(*controller).projects = true
		if teams := must(f.c.ListTeams(f.ctx, carol)); len(teams) != 1 || teams[0].IssueKey != "ENG" || !teams[0].ProjectsEnabled {
			t.Errorf("the team lists as %+v", teams)
		}
	})
}

// An edition without projects has no issue keys: one asked for is refused
// before the repository, and the team says it has none.
func TestAnEditionWithoutProjectsHasNoIssueKeys(t *testing.T) {
	each(t, func(f *fixture) {
		before := f.version(f.team)
		if _, err := f.c.SetIssueKey(f.ctx, f.ch(alice), "ENG"); !errors.Is(err, ErrNoIssueKeys) {
			t.Errorf("SetIssueKey: %v", err)
		}
		if f.version(f.team) != before {
			t.Error("the refused key moved the team's version")
		}
		got := must(f.c.GetTeam(f.ctx, alice, f.team))
		listed := must(f.c.ListTeams(f.ctx, alice))
		created := must(f.c.CreateTeam(f.ctx, alice, "ops"))
		if got.IssueKeys || listed[0].IssueKeys || created.IssueKeys {
			t.Errorf("the team says it has issue keys: %+v %+v %+v", got, listed, created)
		}
	}, withoutIssueKeys())
}
