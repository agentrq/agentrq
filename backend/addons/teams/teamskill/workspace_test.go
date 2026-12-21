// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// An agent makes a team skill from its SKILL.md, in the team workspace it
// names; every workspace shared there reads it, from a fork the parent's,
// and each change is told of once.
func TestWorkspaceTeamSkills_AnAgentMakesOne(t *testing.T) {
	e := newEnv(t)
	rs := e.mustCreate("deploy")
	if rs.Skill.TeamID != coreTeam || rs.Skill.TeamWorkspaceID != backendTW || !rs.Skill.On || rs.File.Version != 1 ||
		rs.Skill.Description != "About deploy." || rs.Skill.SourceType != sourceManual {
		t.Fatalf("created %+v", rs)
	}
	if !slices.Equal(e.events, []string{"team_skill_create 10 100 1"}) || !slices.Equal(e.synced, []int64{alice}) {
		t.Errorf("told of %v, synced %v", e.events, e.synced)
	}
	if keys := e.teamBlobs(); len(keys) != 1 || !strings.HasPrefix(keys[0], "t-") {
		t.Errorf("the team blobs are %v", keys)
	}

	// Bob's workspace, shared into backend, reads it.
	got, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: theirs, UserID: uidStr(bob), Name: "Deploy"})
	if err != nil || got.File.Path != skillMD || got.File.Content != md("deploy", "About deploy.") || len(got.Skill.Files) != 1 {
		t.Fatalf("Bob reads %+v, %v", got, err)
	}
	// A fork reads its parent's.
	sk, err := e.c.GetWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: fork, UserID: uidStr(alice), Name: "deploy"})
	if err != nil || sk.ID != rs.Skill.ID || len(sk.Files) != 1 || sk.Files[0].Version != 1 {
		t.Fatalf("the fork reads %+v, %v", sk, err)
	}
	// beta, shared into docs only, reaches none.
	if _, err := e.c.GetWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: beta, UserID: uidStr(alice), Name: "deploy"}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("beta reads backend's skill: %v", err)
	}
}

// A workspace lists the team skills it reaches and the team workspaces it
// is shared into; an own skill on there of a team skill's name clashes
// with it, and a query narrows the list.
func TestWorkspaceTeamSkills_Listing(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	e.mustCreate("lint")
	e.ownOn[alpha] = map[string]bool{"lint": true}
	out, err := e.c.ListWorkspaceTeamSkills(e.ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: alpha, UserID: uidStr(alice)})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Skills) != 2 || out.Skills[0].Name != "deploy" || out.Skills[0].Clash || !out.Skills[1].Clash ||
		out.Skills[0].TeamWorkspaceName != "backend" {
		t.Errorf("the skills are %+v", out.Skills)
	}
	if len(out.TeamWorkspaces) != 1 || out.TeamWorkspaces[0] != (entity.TeamWorkspaceRef{ID: backendTW, Name: "backend", TeamID: coreTeam, TeamName: "core"}) {
		t.Errorf("the team workspaces are %+v", out.TeamWorkspaces)
	}
	out, err = e.c.ListWorkspaceTeamSkills(e.ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: alpha, UserID: uidStr(alice), Query: "LIN", OnlyOn: true})
	if err != nil || len(out.Skills) != 1 || out.Skills[0].Name != "lint" {
		t.Errorf("the query lists %+v, %v", out, err)
	}
}

// Listing fails with the workspace's owner check, and with each read it
// makes.
func TestWorkspaceTeamSkills_ListingFailures(t *testing.T) {
	list := func(e *env) error {
		_, err := e.c.ListWorkspaceTeamSkills(e.ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: alpha, UserID: uidStr(alice)})
		return err
	}
	e := newEnv(t)
	if _, err := e.c.ListWorkspaceTeamSkills(e.ctx, entity.WorkspaceTeamSkillsRequest{WorkspaceID: alpha, UserID: uidStr(bob)}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob lists Alice's workspace: %v", err)
	}
	e.ownOnErr = errBroken
	if err := list(e); !errors.Is(err, errBroken) {
		t.Errorf("with the own skills unread: %v", err)
	}

	e = newEnv(t)
	e.failStatement("row", "addon_teams_skills", 0)
	if err := list(e); !errors.Is(err, errBroken) {
		t.Errorf("with the skills unread: %v", err)
	}

	e = newEnv(t)
	e.failStatement("row", "sh", 0)
	if err := list(e); !errors.Is(err, errBroken) {
		t.Errorf("with the team workspaces unread: %v", err)
	}
}

// Every write is held to the skill rules, and a refusal says what to do.
func TestWorkspaceTeamSkills_WritesAndTheirRefusals(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	for _, tc := range []struct {
		name, skill, path, content string
		version                    *int64
		status                     int
		text                       string
	}{
		{"a bad name", "Not OK!", "", md("x", "x"), nil, http.StatusUnprocessableEntity, "lowercase letters"},
		{"a bad path", "deploy", "../up", "x", nil, http.StatusUnprocessableEntity, "is not a path"},
		{"a SKILL.md with no frontmatter", "deploy", "", "hello", nil, http.StatusUnprocessableEntity, "no frontmatter"},
		{"a SKILL.md naming another skill", "deploy", "", md("other", "x"), ptr(1), http.StatusUnprocessableEntity, `names the skill "other"`},
		{"a file that is not text", "deploy", "bin.dat", "a\x00b", nil, http.StatusUnprocessableEntity, "is not text"},
		{"a file of a skill not yet made", "fresh", "notes.md", "x", nil, http.StatusUnprocessableEntity, "save its SKILL.md first"},
		{"a SKILL.md replaced without its version", "deploy", "", md("deploy", "New."), nil, http.StatusConflict, "needs the version you read; it is now version 1"},
		{"a SKILL.md saved on an old version", "deploy", "", md("deploy", "New."), ptr(7), http.StatusConflict, "after version 7; it is now version 1"},
		{"a file saved on a version since deleted", "deploy", "gone.md", "x", ptr(1), http.StatusConflict, "was deleted after you read it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.agentSave(alpha, tc.skill, tc.path, tc.content, tc.version)
			if !isRefusal(err, tc.status, tc.text) {
				t.Errorf("got %v, want %d %q", err, tc.status, tc.text)
			}
		})
	}
	if blobs := e.teamBlobs(); len(blobs) != 1 {
		t.Errorf("refused writes left blobs: %v", blobs)
	}

	// A skill holds as many files as the rules allow, SKILL.md among them;
	// a file it has already may still be replaced.
	e.maxFiles = 2
	e.mustSave("deploy", "a.md", "a", nil)
	if _, err := e.agentSave(alpha, "deploy", "b.md", "b", nil); !isRefusal(err, http.StatusUnprocessableEntity, "already has 2 files") {
		t.Errorf("a third file: %v", err)
	}
	if rs := e.mustSave("deploy", "a.md", "a2", ptr(1)); rs.File.Version != 2 || rs.Skill.FileCount != 2 {
		t.Errorf("replacing a.md: %+v", rs)
	}
	if len(e.files.deleted) == 0 {
		t.Error("the replaced blob was not purged")
	}
}

// A skill imported from a repository is marked changed once it is written
// to, or loses a file.
func TestWorkspaceTeamSkills_AChangedImportIsMarked(t *testing.T) {
	e := newEnv(t)
	e.imported = addon.SkillImport{Host: "github", Repo: "acme/skills", Ref: "main", Commit: "abc", Skills: []addon.ImportedSkill{
		{Name: "lint", Description: "Lints.", Dir: "skills/lint", Files: []addon.SkillFile{{Path: skillMD, Content: []byte(md("lint", "Lints."))}, {Path: "a.md", Content: []byte("a")}}},
	}}
	if _, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice), URL: "https://github.com/acme/skills"}); err != nil {
		t.Fatal(err)
	}
	rs := e.mustSave("lint", "b.md", "b", nil)
	if !rs.Skill.LocallyModified || rs.Skill.SourceType != "github" {
		t.Errorf("the written import is %+v", rs.Skill)
	}
	sk, err := e.c.DeleteWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "lint", Path: "a.md"})
	if err != nil || !sk.LocallyModified || sk.FileCount != 2 {
		t.Errorf("deleting a file of the import: %+v, %v", sk, err)
	}
}

// A workspace's agent deleting a team skill opts its workspace out; the
// skill is gone when no workspace is opted in any more.
func TestWorkspaceTeamSkills_OptingOutAndAgentsDeleting(t *testing.T) {
	e := newEnv(t)
	rs := e.mustCreate("deploy")
	e.events = nil
	out, err := e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "deploy"})
	if err != nil || out.Deleted {
		t.Fatalf("alpha opting out: %+v, %v", out, err)
	}
	// Opted out, alpha's agent can no longer change or delete it.
	if _, err := e.agentSave(alpha, "deploy", "", md("deploy", "x"), ptr(1)); !isRefusal(err, http.StatusUnprocessableEntity, "opted out of it") {
		t.Errorf("writing an opted-out skill: %v", err)
	}
	if _, err := e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "deploy"}); !isRefusal(err, http.StatusUnprocessableEntity, "opted out of it") {
		t.Errorf("deleting an opted-out skill: %v", err)
	}
	// Opted back in, it lists as on.
	on, err := e.c.SetWorkspaceTeamSkill(e.ctx, entity.SetWorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), SkillID: rs.Skill.ID, On: true})
	if err != nil || !on.On || on.ID != rs.Skill.ID {
		t.Fatalf("opting back in: %+v, %v", on, err)
	}
	e.ownOn[theirs] = map[string]bool{"deploy": true}
	off, err := e.c.SetWorkspaceTeamSkill(e.ctx, entity.SetWorkspaceTeamSkillRequest{WorkspaceID: theirs, UserID: uidStr(bob), SkillID: rs.Skill.ID, On: false})
	if err != nil || off.On || !off.Clash {
		t.Fatalf("Bob opting out: %+v, %v", off, err)
	}
	out, err = e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "deploy"})
	if err != nil || !out.Deleted {
		t.Fatalf("the last workspace opting out: %+v, %v", out, err)
	}
	if e.teamSkillCount(backendTW) != 0 || len(e.teamBlobs()) != 0 {
		t.Errorf("the deleted skill stays: %d rows, blobs %v", e.teamSkillCount(backendTW), e.teamBlobs())
	}
	want := []string{"team_skill_opt_out 10 100 1", "team_skill_opt_in 10 100 1", "team_skill_opt_out 11 200 1", "team_skill_opt_out 10 100 1", "team_skill_delete 10 100 1"}
	if !slices.Equal(e.events, want) {
		t.Errorf("told of %v, want %v", e.events, want)
	}
}

// Opting in or out is refused for a workspace not the caller's or a skill
// it does not reach, and fails with the reads after it.
func TestWorkspaceTeamSkills_SettingFailures(t *testing.T) {
	e := newEnv(t)
	rs := e.mustCreate("deploy")
	set := func(ws int64, user string, skillID int64) error {
		_, err := e.c.SetWorkspaceTeamSkill(e.ctx, entity.SetWorkspaceTeamSkillRequest{WorkspaceID: ws, UserID: user, SkillID: skillID, On: true})
		return err
	}
	if err := set(alpha, uidStr(bob), rs.Skill.ID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob setting Alice's workspace: %v", err)
	}
	if err := set(beta, uidStr(alice), rs.Skill.ID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("beta setting backend's skill: %v", err)
	}
	e.ownOnErr = errBroken
	if err := set(alpha, uidStr(alice), rs.Skill.ID); !errors.Is(err, errBroken) {
		t.Errorf("with the own skills unread: %v", err)
	}
	e.ownOnErr = nil

	// A skill deleted as it is set is not found.
	e.onChanged = func(string) { e.db.Where("id = ?", rs.Skill.ID).Delete(&teammodel.TeamSkill{}) }
	if err := set(alpha, uidStr(alice), rs.Skill.ID); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a skill deleted meanwhile: %v", err)
	}

	e = newEnv(t)
	rs = e.mustCreate("deploy")
	e.failStatement("row", "addon_teams_skills", 0)
	if err := set(alpha, uidStr(alice), rs.Skill.ID); !errors.Is(err, errBroken) {
		t.Errorf("with the list unread: %v", err)
	}
}

// The reads of one team skill fail with the owner check, the name, the
// skill, its files and their content.
func TestWorkspaceTeamSkills_ReadFailures(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	req := entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "deploy"}
	if _, err := e.c.GetWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(bob), Name: "deploy"}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob reading Alice's workspace: %v", err)
	}
	if _, err := e.c.GetWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "Not OK!"}); !isRefusal(err, http.StatusUnprocessableEntity, "lowercase") {
		t.Errorf("a bad name: %v", err)
	}
	if _, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "nope"}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a file of no skill: %v", err)
	}
	for _, tc := range []struct {
		path string
		ok   func(error) bool
	}{
		{"/abs", func(err error) bool { return isRefusal(err, http.StatusUnprocessableEntity, "is not a path") }},
		{"missing.md", func(err error) bool { return errors.Is(err, addon.ErrNotFound) }},
	} {
		req.Path = tc.path
		if _, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, req); !tc.ok(err) {
			t.Errorf("reading %s: %v", tc.path, err)
		}
	}
	req.Path = ""
	key := e.teamBlobs()[0]
	e.files.failLoad = map[string]bool{key: true}
	if _, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, req); !errors.Is(err, errBroken) {
		t.Errorf("with the content unread: %v", err)
	}
	e.files.failLoad = nil

	// The file is read first, then the list of files.
	e.failStatement("query", "addon_teams_skill_files", 1)
	if _, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, req); !errors.Is(err, errBroken) {
		t.Errorf("with the files unlisted: %v", err)
	}
	if _, err := e.c.GetWorkspaceTeamSkill(e.ctx, req); !errors.Is(err, errBroken) {
		t.Errorf("reading the skill with its files unlisted: %v", err)
	}
}

// Saving fails with the owner check, the reads it makes, the file store
// and the store's write, leaving no blob behind.
func TestWorkspaceTeamSkills_SaveFailures(t *testing.T) {
	e := newEnv(t)
	if _, err := e.c.SaveWorkspaceTeamSkillFile(e.ctx, entity.SaveWorkspaceTeamSkillFileRequest{WorkspaceID: alpha, UserID: uidStr(bob), Name: "x"}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob saving to Alice's workspace: %v", err)
	}
	if _, err := e.agentSave(alpha, "Not OK!", "", md("x", "x"), nil); !isRefusal(err, http.StatusUnprocessableEntity, "lowercase") {
		t.Errorf("a bad name: %v", err)
	}
	// A new skill in a team workspace alpha is not shared into.
	if _, err := e.c.SaveWorkspaceTeamSkillFile(e.ctx, entity.SaveWorkspaceTeamSkillFileRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "x",
		Content: md("x", "x"), TeamWorkspaceID: docsTW}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("a skill in docs from alpha: %v", err)
	}
	// The file store failing a new skill's SKILL.md, then an existing one's.
	e.files.failSaveAt = 1
	if _, err := e.agentSave(alpha, "deploy", "", md("deploy", "x"), nil); !errors.Is(err, errBroken) {
		t.Errorf("with the store failing a new skill: %v", err)
	}
	e.files.failSaveAt = 0
	e.mustCreate("deploy")
	e.files.failSaveAt = e.files.saves + 1
	if _, err := e.agentSave(alpha, "deploy", "a.md", "a", nil); !errors.Is(err, errBroken) {
		t.Errorf("with the store failing a new file: %v", err)
	}
	e.files.failSaveAt = 0
	if len(e.teamBlobs()) != 1 {
		t.Errorf("failed saves left blobs: %v", e.teamBlobs())
	}

	e = newEnv(t)
	e.failStatement("query", "addon_teams_skills", 0)
	if _, err := e.agentSave(alpha, "deploy", "", md("deploy", "x"), nil); !errors.Is(err, errBroken) {
		t.Errorf("with the skill unread: %v", err)
	}

	e = newEnv(t)
	e.mustCreate("deploy")
	e.failStatement("query", "addon_teams_skill_files", 0)
	if _, err := e.agentSave(alpha, "deploy", "a.md", "a", nil); !errors.Is(err, errBroken) {
		t.Errorf("with the file unread: %v", err)
	}

	// A write that conflicts, whose current version is then unreadable.
	e = newEnv(t)
	e.mustCreate("deploy")
	e.files.onDelete = func(string) { e.closeDB() }
	if _, err := e.agentSave(alpha, "deploy", "", md("deploy", "x"), ptr(3)); err == nil || isRefusal(err, http.StatusConflict, "") {
		t.Errorf("with the current version unread: %v; want the read's error, not a conflict", err)
	}
}

// Deleting a file of a team skill keeps its SKILL.md, and fails with the
// owner check, a bad path and a file it does not have.
func TestWorkspaceTeamSkills_DeletingAFile(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	e.mustSave("deploy", "a.md", "a", nil)
	del := func(user, path string) (*entity.TeamSkill, error) {
		return e.c.DeleteWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: user, Name: "deploy", Path: path})
	}
	if _, err := del(uidStr(bob), "a.md"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob deleting from Alice's workspace: %v", err)
	}
	if _, err := del(uidStr(alice), skillMD); !isRefusal(err, http.StatusUnprocessableEntity, "cannot lose its SKILL.md") {
		t.Errorf("deleting the SKILL.md: %v", err)
	}
	if _, err := del(uidStr(alice), "../a"); !isRefusal(err, http.StatusUnprocessableEntity, "is not a path") {
		t.Errorf("deleting a bad path: %v", err)
	}
	if _, err := del(uidStr(alice), "b.md"); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("deleting a file it has not: %v", err)
	}
	e.synced = nil
	sk, err := del(uidStr(alice), "a.md")
	if err != nil || sk.FileCount != 1 || sk.LocallyModified {
		t.Fatalf("deleting a.md: %+v, %v", sk, err)
	}
	if !slices.Equal(e.synced, []int64{alice}) || len(e.teamBlobs()) != 1 {
		t.Errorf("synced %v, blobs %v", e.synced, e.teamBlobs())
	}
}

// An agent deleting a team skill fails with the owner check, and with the
// store's write.
func TestWorkspaceTeamSkills_DeleteFailures(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	if _, err := e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(bob), Name: "deploy"}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("Bob deleting from Alice's workspace: %v", err)
	}
	e.failStatement("delete", "addon_teams_skill_files", 0)
	if _, err := e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: theirs, UserID: uidStr(bob), Name: "deploy"}); err != nil {
		t.Fatalf("Bob opting out: %v", err)
	}
	if _, err := e.c.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "deploy"}); !errors.Is(err, errBroken) {
		t.Errorf("with the files undeletable: %v", err)
	}
}

// A team workspace holds as many skills as the cap allows; a name it has
// already is a conflict.
func TestWorkspaceTeamSkills_TheCapAndTheName(t *testing.T) {
	e := newEnv(t)
	e.maxSkills = 1
	e.mustCreate("deploy")
	if _, err := e.agentSave(alpha, "lint", "", md("lint", "x"), nil); !isRefusal(err, http.StatusUnprocessableEntity, "already holds 1 skills") {
		t.Errorf("one over the cap: %v", err)
	}
	if len(e.teamBlobs()) != 1 {
		t.Errorf("a refused skill left its blob: %v", e.teamBlobs())
	}
}

// With no cap set, a team workspace holds DefaultSkillsPerWorkspace skills;
// and with nothing to tell changes to, none is told.
func TestWorkspaceTeamSkills_TheDefaultCap(t *testing.T) {
	e := newEnv(t, noCounts)
	full := make([]teamrepo.Skill, DefaultSkillsPerWorkspace)
	for i := range full {
		full[i] = teamrepo.Skill{ID: e.ids(), TeamWorkspaceID: backendTW, Name: "s" + strconv.Itoa(i)}
	}
	if err := e.db.Create(&full).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.agentSave(alpha, "deploy", "", md("deploy", "x"), nil); !isRefusal(err, http.StatusUnprocessableEntity, "already holds 100 skills") {
		t.Errorf("over the default cap: %v", err)
	}
	e.db.Where("team_workspace_id = ?", backendTW).Delete(&teamrepo.Skill{})
	e.mustCreate("deploy")
	if len(e.events) != 0 {
		t.Errorf("told of %v with nothing to tell", e.events)
	}
}
