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
		if err != nil || team.IssueKey != "ENG" || team.Version != before+1 || team.ProjectsEnabled {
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
