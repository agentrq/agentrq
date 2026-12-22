// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// keepEnv is an env where Alice's alpha and gamma, both shared into
// backend, are opted into its deploy, lint and notes, and her beta into
// docs' notes; Bob's theirs is opted into backend's too. Alice's own
// account has deploy with the team's files, a lint of its own, and a
// lint-backend. It gives the team skills' ids, by "<team workspace>/<name>".
func keepEnv(t *testing.T, opts ...envOption) (*env, map[string]int64) {
	t.Helper()
	e := newEnv(t, opts...)
	if err := e.db.Create(&teammodel.WorkspaceShare{ID: 4, TeamID: coreTeam, WorkspaceID: gamma, UserID: alice, TeamWorkspaceID: backendTW}).Error; err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, name := range []string{"deploy", "lint", "notes"} {
		ids["backend/"+name] = e.mustCreate(name).Skill.ID
	}
	notes, err := e.c.SaveWorkspaceTeamSkillFile(e.ctx, entity.SaveWorkspaceTeamSkillFileRequest{
		WorkspaceID: beta, UserID: uidStr(alice), Name: "notes", Content: md("notes", "About notes."), TeamWorkspaceID: docsTW})
	if err != nil {
		t.Fatal(err)
	}
	ids["docs/notes"] = notes.Skill.ID
	e.giveOwn(alice, "deploy", 0, map[string]string{skillMD: md("deploy", "About deploy.")})
	e.giveOwn(alice, "lint", 0, map[string]string{skillMD: md("lint", "Ours.")})
	e.giveOwn(alice, "lint-backend", 0, map[string]string{skillMD: md("lint-backend", "Taken.")})
	return e, ids
}

// copyNames is the names of a plan's new account skills, sorted.
func (e *env) copyNames(plan teamrepo.SkillCopies) []string {
	var names []string
	for _, w := range plan.Skills {
		names = append(names, e.acc.written[w.ID].Name)
	}
	slices.Sort(names)
	return names
}

// onIn is the names of Alice's own skills on in a workspace, sorted.
func (e *env) onIn(workspaceID int64) []string {
	var names []string
	e.db.Table("workspace_skills").Joins("JOIN skills ON skills.id = workspace_skills.skill_id").
		Where("workspace_skills.workspace_id = ?", workspaceID).Order("skills.name").Pluck("skills.name", &names)
	return names
}

var leavingAlice = teamrepo.SkillsLeaving{TeamID: coreTeam, UserID: alice}

// A member who leaves keeps every team skill a workspace of theirs was
// opted into, on in it: their own skill when it has the same files, a copy
// under <name>-<team workspace> (then numbered) when theirs differs or a
// copy took the name already, and a copy of its own name otherwise, its
// SKILL.md renamed to match. The step the plan gives stores it.
func TestKeepTeamSkills_LeavingKeepsCopies(t *testing.T) {
	e, _ := keepEnv(t)
	keep, written, err := e.c.KeepTeamSkills(e.ctx, leavingAlice)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 3 {
		t.Errorf("wrote %v, want the three copies' SKILL.md", written)
	}
	if err := e.db.Transaction(func(tx *gorm.DB) error { return keep(tx, time.Now()) }); err != nil {
		t.Fatalf("storing the plan: %v", err)
	}
	want := []string{"deploy", "lint-backend-2", "notes"}
	for _, ws := range []int64{alpha, gamma} {
		if got := e.onIn(ws); !slices.Equal(got, want) {
			t.Errorf("on in %d: %v, want %v", ws, got, want)
		}
	}
	if got := e.onIn(beta); !slices.Equal(got, []string{"notes-docs"}) {
		t.Errorf("on in beta: %v", got)
	}
	lint, _ := ownSkillOf(e.db, alice, "lint-backend-2")
	body, err := e.acc.blobs.Load(ownFiles(e.db, lint.ID)[0].StorageID)
	if err != nil || !strings.Contains(string(body), "name: lint-backend-2\n") || !strings.Contains(string(body), "About lint.") {
		t.Errorf("the renamed copy's SKILL.md is %q, %v", body, err)
	}
	if copied := e.acc.written[lint.ID]; copied.Source.Type != sourceManual || copied.Description != "About lint." {
		t.Errorf("the copy is %+v", copied)
	}
}

// A plan reads each team skill's files once, and each owner's names once:
// the whole team leaving keeps for Alice and Bob alike.
func TestKeepTeamSkills_TheWholeTeam(t *testing.T) {
	e, _ := keepEnv(t)
	plan, written, err := e.c.PlanKeep(e.ctx, teamrepo.SkillsLeaving{TeamID: coreTeam})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.copyNames(plan); !slices.Equal(got, []string{"deploy", "lint", "lint-backend-2", "notes", "notes", "notes-docs"}) || len(written) != 6 {
		t.Errorf("the copies are %v, %d blobs", got, len(written))
	}
	if len(plan.Kept) != 10 || len(plan.On) != 10 {
		t.Errorf("kept %d, on %d; want ten workspaces' skills", len(plan.Kept), len(plan.On))
	}
	if sums, ok := plan.Names[teamrepo.OwnSkillName{UserID: bob, Name: "deploy"}]; !ok || sums != "" {
		t.Errorf("the plan read Bob's deploy as %q, %v", sums, ok)
	}

	// Nothing to keep is an empty plan.
	plan, written, err = e.c.PlanKeep(e.ctx, teamrepo.SkillsLeaving{TeamID: opsTeam})
	if err != nil || len(plan.Kept)+len(plan.Skills)+len(written) != 0 {
		t.Errorf("a plan for nobody: %+v %v %v", plan, written, err)
	}
}

// A plan that fails leaves no blob behind: it fails with the reads it
// makes, the team skills' files, a SKILL.md it cannot rename and the
// account skills' write.
func TestKeepTeamSkills_Failures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ func(e *env, ids map[string]int64)
	}{
		{"listing the skills", func(e *env, _ map[string]int64) { e.failStatement("row", "sh", 0) }},
		{"listing a team skill's files", func(e *env, _ map[string]int64) { e.failStatement("query", "addon_teams_skill_files", 0) }},
		{"reading an own name", func(e *env, _ map[string]int64) { e.acc.sumsErr["deploy"] = errBroken }},
		{"reading a free name", func(e *env, _ map[string]int64) { e.acc.sumsErr["lint-backend"] = errBroken }},
		{"reading a blob", func(e *env, ids map[string]int64) {
			e.files.failLoad = map[string]bool{e.teamFiles(ids["docs/notes"])[0].StorageID: true}
		}},
		{"renaming a copy", func(e *env, ids map[string]int64) {
			_ = e.files.Save(e.teamFiles(ids["backend/lint"])[0].StorageID, []byte("no frontmatter"))
		}},
		{"writing a copy", func(e *env, _ map[string]int64) { e.acc.writeErr = errBroken }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, ids := keepEnv(t)
			before := e.ownBlobs()
			tc.break_(e, ids)
			if _, _, err := e.c.KeepTeamSkills(e.ctx, leavingAlice); err == nil {
				t.Fatal("the plan did not fail")
			}
			if after := e.ownBlobs(); !slices.Equal(after, before) {
				t.Errorf("a failed plan left blobs %v, %v before", after, before)
			}
		})
	}
}

// On a server whose account skills purge nothing, a failed plan's copies
// are left as they are.
func TestKeepTeamSkills_NoPurge(t *testing.T) {
	e, ids := keepEnv(t, noPurge)
	before := len(e.ownBlobs())
	e.files.failLoad = map[string]bool{e.teamFiles(ids["docs/notes"])[0].StorageID: true}
	if _, _, err := e.c.PlanKeep(e.ctx, leavingAlice); !errors.Is(err, errBroken) {
		t.Fatalf("the plan: %v", err)
	}
	if after := len(e.ownBlobs()); after != before+2 {
		t.Errorf("%d own blobs, %d before; want the two copies written", after, before)
	}
}

// teamFiles is a team skill's files' rows.
func (e *env) teamFiles(skillID int64) []teamrepo.SkillFile {
	e.t.Helper()
	files, err := e.store.SkillFiles(e.ctx, skillID)
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

// A team skill's files go to Git Sync with their content, but for a path a
// skill may not hold; a deleted team's blobs are purged.
func TestKeepTeamSkills_GitFilesAndPurges(t *testing.T) {
	e := newEnv(t)
	id := e.mustCreate("deploy").Skill.ID
	e.mustSave("deploy", "a.md", "a", nil)
	if err := e.db.Create(&teamrepo.SkillFile{ID: e.ids(), SkillID: id, Path: "../escape", StorageID: "t-x/escape", Version: 1}).Error; err != nil {
		t.Fatal(err)
	}
	files, err := e.c.GitFiles(e.ctx, id)
	if err != nil || len(files) != 2 || files[0].Path != skillMD || string(files[1].Content) != "a" {
		t.Fatalf("the git files are %+v, %v", files, err)
	}
	e.files.failLoad = map[string]bool{e.teamFiles(id)[1].StorageID: true}
	if _, err := e.c.GitFiles(e.ctx, id); !errors.Is(err, errBroken) {
		t.Errorf("with a blob unread: %v", err)
	}
	e.files.failLoad = nil
	e.failStatement("query", "addon_teams_skill_files", 0)
	if _, err := e.c.GitFiles(e.ctx, id); !errors.Is(err, errBroken) {
		t.Errorf("with the files unlisted: %v", err)
	}

	blobs := e.teamBlobs()
	e.c.PurgeTeamSkillBlobs(append(blobs, ""))
	if len(e.teamBlobs()) != 0 || slices.Contains(e.files.deleted, "") {
		t.Errorf("after the purge: %v, deleted %v", e.teamBlobs(), e.files.deleted)
	}
	e.c.PurgeSkillBlobs([]string{"u-1/1"})
	if !slices.Equal(e.acc.purged, []string{"u-1/1"}) {
		t.Errorf("purged %v", e.acc.purged)
	}
}

// A copy's new name carries its team workspace's name, folded to what a
// skill name allows and cut short, then a number; with a team workspace
// name of nothing it may carry, only a number. It is cut to the longest a
// name may be, never ending in a hyphen before its suffix.
func TestKeepTeamSkills_FreeNames(t *testing.T) {
	taken := map[string]bool{"lint-backend-infra": true, "lint-2": true}
	free := func(n string) (bool, error) { return !taken[n], nil }
	for _, tc := range []struct{ name, place, want string }{
		{"lint", "Backend & Infra!", "lint-backend-infra-2"},
		{"lint", "!!!", "lint-3"},
		{"lint", "--Docs--", "lint-docs"},
		{strings.Repeat("a", maxNameLength), "Docs", strings.Repeat("a", maxNameLength-len("-docs")) + "-docs"},
		{strings.Repeat("a", maxNameLength-len("-docs")-1) + "-bbbbb", "docs", strings.Repeat("a", maxNameLength-len("-docs")-1) + "-docs"},
		{"lint", strings.Repeat("ab", 20), "lint-" + strings.Repeat("ab", maxSlugLength/2)},
		{"lint", strings.Repeat("a", maxSlugLength-1) + "-bbb", "lint-" + strings.Repeat("a", maxSlugLength-1)},
	} {
		got, err := freeName(tc.name, tc.place, maxNameLength, free)
		if err != nil || got != tc.want || len(got) > maxNameLength {
			t.Errorf("freeName(%q, %q) = %q, %v; want %q", tc.name, tc.place, got, err, tc.want)
		}
	}
	if _, err := freeName("lint", "docs", maxNameLength, func(string) (bool, error) { return false, addon.ErrNotFound }); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("with the names unread: %v", err)
	}
}
