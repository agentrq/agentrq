// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"strings"
	"testing"
)

// A team skill says whose it is wherever the agent meets it, a save says
// where it went, and a delete tells the agent it opted this workspace out
// rather than deleting it; new skills go where the team fields say.
func TestTeamSkillsAreNamedAsTheTeams(t *testing.T) {
	g := WorkspaceSkills(nil)
	if len(g.SaveFields) != 2 || g.SaveFields[0].Name != "team" || !g.SaveFields[0].Bool || g.SaveFields[1].Name != "teamWorkspace" || g.SaveFields[1].Bool {
		t.Errorf("save fields %+v", g.SaveFields)
	}
	w := g.Texts
	if got := w.Listed("Backend"); got != " (team workspace Backend)" {
		t.Errorf("listed %q", got)
	}
	if got := w.Loaded("Backend", 3); !strings.Contains(got, "This skill is your team's, in team workspace Backend: this file is version 3. Send \"version\": 3") {
		t.Errorf("loaded %q", got)
	}
	if got := w.Saved("skill://new/SKILL.md", 1, "Backend", 1); got != "Saved skill://new/SKILL.md (1 bytes) in team workspace Backend, version 1." {
		t.Errorf("saved %q", got)
	}
	if got := w.Left("skill://tdd", "Backend", false); !strings.HasPrefix(got, "This workspace is opted out of skill://tdd, the team's skill in team workspace Backend; the workspaces still opted in keep it.") {
		t.Errorf("an opt-out %q", got)
	}
	if got := w.Left("skill://tdd", "Backend", true); !strings.HasSuffix(got, "as no workspace was opted into it any more, it is deleted.") {
		t.Errorf("the last opt-out %q", got)
	}
	if got := w.Hidden("tdd", "Backend"); !strings.HasPrefix(got, `skill "tdd" is the team's, in team workspace "Backend", and this workspace is opted out of it`) {
		t.Errorf("hidden %q", got)
	}
	if !strings.Contains(w.Save, "where it is the team's unless team is false") {
		t.Errorf("save %q", w.Save)
	}
}
