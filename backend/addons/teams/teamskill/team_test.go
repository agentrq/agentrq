// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamskill

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

// A member manages the team workspace's skills from the team's page: a
// SKILL.md makes one, named by it; a file of it is read, written on its
// version and deleted; and the skill is deleted for every workspace.
func TestTeamSkills_TheTeamsPage(t *testing.T) {
	e := newEnv(t)
	rs, err := e.c.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: member(bob), Content: md("deploy", "Ships.")})
	if err != nil || rs.Skill.Name != "deploy" || rs.Skill.TeamID != coreTeam || !rs.Skill.On {
		t.Fatalf("Bob making deploy: %+v, %v", rs, err)
	}
	id := rs.Skill.ID
	req := member(alice)
	req.SkillID = id
	if _, err := e.c.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: withPath(req, "a.md"), Content: "a"}); err != nil {
		t.Fatal(err)
	}
	rs, err = e.c.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: req, Content: md("deploy", "Ships fast."), Version: ptr(1)})
	if err != nil || rs.File.Version != 2 || rs.Skill.Description != "Ships fast." {
		t.Fatalf("Alice rewriting the SKILL.md: %+v, %v", rs, err)
	}

	list, err := e.c.ListTeamSkills(e.ctx, member(alice))
	if err != nil || len(list) != 1 || list[0].ID != id || !list[0].On || list[0].TeamWorkspaceName != "backend" {
		t.Fatalf("the list is %+v, %v", list, err)
	}
	sk, err := e.c.GetTeamSkill(e.ctx, req)
	if err != nil || len(sk.Files) != 2 || sk.Files[1].Path != "a.md" {
		t.Fatalf("the skill is %+v, %v", sk, err)
	}
	f, err := e.c.GetTeamSkillFile(e.ctx, withPath(req, "a.md"))
	if err != nil || f.File.Content != "a" {
		t.Fatalf("a.md is %+v, %v", f, err)
	}
	sk, err = e.c.DeleteTeamSkillFile(e.ctx, withPath(req, "a.md"))
	if err != nil || sk.FileCount != 1 {
		t.Fatalf("deleting a.md: %+v, %v", sk, err)
	}
	if err := e.c.DeleteTeamSkill(e.ctx, req); err != nil {
		t.Fatal(err)
	}
	if e.teamSkillCount(backendTW) != 0 || len(e.teamBlobs()) != 0 {
		t.Errorf("the deleted skill stays: blobs %v", e.teamBlobs())
	}
	want := []string{"team_skill_create 11 0 1", "team_skill_delete 10 0 1"}
	if !slices.Equal(e.events, want) || !slices.Equal(e.synced, []int64{bob, alice, alice, alice, alice}) {
		t.Errorf("told of %v, synced %v", e.events, e.synced)
	}
}

// withPath is req naming the file path.
func withPath(req entity.TeamSkillsRequest, path string) entity.TeamSkillsRequest {
	req.Path = path
	return req
}

// The team's page is only its members', each skill only its team
// workspace's; writes from it are held to the rules, and fail with the
// reads and writes they make.
func TestTeamSkills_TheTeamsPageRefusals(t *testing.T) {
	e := newEnv(t)
	id := e.mustCreate("deploy").Skill.ID
	outsider := entity.TeamSkillsRequest{UserID: alice, TeamID: opsTeam, TeamWorkspaceID: infraTW, SkillID: id}
	if _, err := e.c.ListTeamSkills(e.ctx, outsider); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("listing another team's: %v", err)
	}
	inDocs := entity.TeamSkillsRequest{UserID: alice, TeamID: coreTeam, TeamWorkspaceID: docsTW, SkillID: id}
	for name, call := range map[string]func(entity.TeamSkillsRequest) error{
		"get":        func(r entity.TeamSkillsRequest) error { _, err := e.c.GetTeamSkill(e.ctx, r); return err },
		"get a file": func(r entity.TeamSkillsRequest) error { _, err := e.c.GetTeamSkillFile(e.ctx, r); return err },
		"delete":     func(r entity.TeamSkillsRequest) error { return e.c.DeleteTeamSkill(e.ctx, r) },
		"delete file": func(r entity.TeamSkillsRequest) error {
			_, err := e.c.DeleteTeamSkillFile(e.ctx, withPath(r, "a.md"))
			return err
		},
		"save": func(r entity.TeamSkillsRequest) error {
			_, err := e.c.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: r, Content: "x"})
			return err
		},
	} {
		if err := call(outsider); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("%s from another team: %v", name, err)
		}
		if err := call(inDocs); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("%s through another team workspace: %v", name, err)
		}
	}

	for _, tc := range []struct {
		name, path, content string
		status              int
		text                string
	}{
		{"a new skill from another file", "a.md", "a", http.StatusUnprocessableEntity, "starts with its SKILL.md"},
		{"a new skill with no frontmatter", "", "hello", http.StatusUnprocessableEntity, "no frontmatter"},
		{"a name the team workspace has", "", md("deploy", "Again."), http.StatusConflict, `already has a skill named "deploy"`},
	} {
		_, err := e.c.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: withPath(member(alice), tc.path), Content: tc.content})
		if !isRefusal(err, tc.status, tc.text) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	req := member(alice)
	req.SkillID = id
	if _, err := e.c.DeleteTeamSkillFile(e.ctx, withPath(req, skillMD)); !isRefusal(err, http.StatusUnprocessableEntity, "cannot lose its SKILL.md") {
		t.Errorf("deleting the SKILL.md: %v", err)
	}
	if _, err := e.c.GetTeamSkillFile(e.ctx, withPath(req, "nope.md")); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("reading a file it has not: %v", err)
	}

	e.failStatement("delete", "addon_teams_skill_files", 0)
	if err := e.c.DeleteTeamSkill(e.ctx, req); !errors.Is(err, errBroken) {
		t.Errorf("with the files undeletable: %v", err)
	}
	e.failStatement("query", "addon_teams_skill_files", 0)
	if _, err := e.c.GetTeamSkill(e.ctx, req); !errors.Is(err, errBroken) {
		t.Errorf("with the files unlisted: %v", err)
	}
}

// An import from GitHub or GitLab saves the skills read into the team
// workspace, telling its progress, and skips a name it has already unless
// told to overwrite it; what the import skipped or offers is passed on.
func TestTeamSkills_Import(t *testing.T) {
	e := newEnv(t)
	e.mustCreate("deploy")
	e.events = nil
	e.imported = addon.SkillImport{Host: "gitlab", Repo: "acme/skills", Ref: "main", Commit: "abc", TooLarge: true,
		Skills: []addon.ImportedSkill{
			{Name: "deploy", Dir: "deploy", Files: []addon.SkillFile{{Path: skillMD, Content: []byte(md("deploy", "Imported."))}}},
			{Name: "lint", Description: "Lints.", Dir: "lint", Files: []addon.SkillFile{{Path: skillMD, Content: []byte(md("lint", "Lints."))}, {Path: "a.md", Content: []byte("a")}}},
		},
		Skipped:    []addon.SkillImportSkip{{Name: "huge", Path: "huge", Reason: "too large"}},
		Candidates: []addon.SkillImportCandidate{{Name: "lint", Path: "lint", SkillBytes: 12}},
	}
	var progress [][2]int
	req := entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice), URL: "https://gitlab.com/acme/skills", Skills: []string{"deploy", "lint"},
		Progress: func(done, total int) { progress = append(progress, [2]int{done, total}) }}
	out, err := e.c.ImportTeamSkills(e.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Imported) != 1 || out.Imported[0].Name != "lint" || out.Imported[0].SourceType != "gitlab" || out.Imported[0].SourcePath != "lint" ||
		out.SourceRepo != "acme/skills" || out.SourceCommit != "abc" || !out.TooLarge || len(out.Candidates) != 1 {
		t.Fatalf("imported %+v", out)
	}
	if len(out.Skipped) != 2 || out.Skipped[0].Name != "huge" || out.Skipped[1].Name != "deploy" {
		t.Errorf("skipped %+v", out.Skipped)
	}
	if !slices.Equal(progress, [][2]int{{0, 2}, {1, 2}, {2, 2}}) {
		t.Errorf("the progress told is %v", progress)
	}
	if len(e.imports) != 1 || e.imports[0].URL != req.URL || !slices.Equal(e.imports[0].Skills, req.Skills) {
		t.Errorf("the importer was asked %+v", e.imports)
	}
	if !slices.Equal(e.events, []string{"team_skill_create 10 0 1"}) {
		t.Errorf("told of %v", e.events)
	}

	// With overwrite, deploy is replaced, keeping its id; its old file goes.
	before := e.teamBlobs()
	req.Overwrite, req.Progress = true, nil
	e.imported.Skills = e.imported.Skills[:1]
	out, err = e.c.ImportTeamSkills(e.ctx, req)
	if err != nil || len(out.Imported) != 1 || out.Imported[0].Description != "" || out.Imported[0].TeamWorkspaceName != "backend" {
		t.Fatalf("overwriting deploy: %+v, %v", out, err)
	}
	if after := e.teamBlobs(); len(after) != len(before) || slices.Equal(after, before) {
		t.Errorf("the blobs were %v, are %v", before, after)
	}
	if len(e.events) != 1 {
		t.Errorf("a replaced skill was told of as made: %v", e.events)
	}
}

// An import is refused on a server that imports none, for too many skills
// and for a non-member; it fails with the importer, and a skill that cannot
// be saved is skipped, its blobs gone, telling why.
func TestTeamSkills_ImportFailures(t *testing.T) {
	e := newEnv(t, noImporter)
	if _, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice)}); !isRefusal(err, http.StatusBadGateway, "not available") {
		t.Errorf("with no importer: %v", err)
	}

	e = newEnv(t)
	if _, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice), Skills: make([]string, maxImportSelected+1)}); !isRefusal(err, http.StatusUnprocessableEntity, "at most 256") {
		t.Errorf("too many skills: %v", err)
	}
	outsider := entity.TeamSkillsRequest{UserID: alice, TeamID: opsTeam, TeamWorkspaceID: infraTW}
	if _, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: outsider}); !errors.Is(err, addon.ErrNotFound) {
		t.Errorf("into another team: %v", err)
	}
	e.importErr = errBroken
	if _, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice)}); !errors.Is(err, errBroken) {
		t.Errorf("with the importer failing: %v", err)
	}
	e.importErr = nil

	two := addon.ImportedSkill{Name: "lint", Dir: "lint", Files: []addon.SkillFile{{Path: skillMD, Content: []byte(md("lint", "x"))}, {Path: "a.md", Content: []byte("a")}}}
	e.imported = addon.SkillImport{Repo: "acme/skills", Skills: []addon.ImportedSkill{two}}
	e.files.failSaveAt = 2
	out, err := e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice)})
	if err != nil || len(out.Imported) != 0 || len(out.Skipped) != 1 || !isSkippedFor(out.Skipped[0], "could not be saved") {
		t.Fatalf("with the store failing: %+v, %v", out, err)
	}
	e.files.failSaveAt = 0
	if len(e.teamBlobs()) != 0 || len(e.synced) != 0 {
		t.Errorf("a failed import left blobs %v, synced %v", e.teamBlobs(), e.synced)
	}

	e.maxSkills = 0
	e.mustCreate("deploy")
	e.maxSkills = 1
	out, err = e.c.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: member(alice)})
	if err != nil || len(out.Skipped) != 1 || !isSkippedFor(out.Skipped[0], "already holds 1 skills") {
		t.Fatalf("over the cap: %+v, %v", out, err)
	}
	if len(e.teamBlobs()) != 1 {
		t.Errorf("a refused import left blobs %v", e.teamBlobs())
	}
}

// isSkippedFor reports whether s is a skill skipped for a reason that
// holds text.
func isSkippedFor(s entity.SkillImportSkip, text string) bool {
	return s.Name != "" && strings.Contains(s.Reason, text)
}

// Alice gives her own skill to a team workspace her workspace is shared
// into: it keeps its id and files, her copies' blobs are purged, and it is
// told of once.
func TestTeamSkills_GivingOne(t *testing.T) {
	e := newEnv(t)
	id := e.giveOwn(alice, "deploy", 0, map[string]string{skillMD: md("deploy", "Own."), "a.md": "a"})
	sk, err := e.c.GiveSkillToTeam(e.ctx, entity.GiveSkillToTeamRequest{WorkspaceID: alpha, UserID: uidStr(alice), Name: "Deploy", TeamWorkspaceID: backendTW})
	if err != nil || sk.ID != id || sk.TeamWorkspaceID != backendTW || sk.FileCount != 2 {
		t.Fatalf("giving deploy: %+v, %v", sk, err)
	}
	if len(e.ownBlobs()) != 0 || len(e.teamBlobs()) != 2 {
		t.Errorf("own blobs %v stay, team blobs %v", e.ownBlobs(), e.teamBlobs())
	}
	f, err := e.c.GetWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: theirs, UserID: uidStr(bob), Name: "deploy", Path: "a.md"})
	if err != nil || f.File.Content != "a" {
		t.Errorf("Bob reads the given a.md as %+v, %v", f, err)
	}
	if !slices.Equal(e.events, []string{"team_skill_give 10 100 1"}) || !slices.Equal(e.synced, []int64{alice}) {
		t.Errorf("told of %v, synced %v", e.events, e.synced)
	}
}

// Giving is refused for a name that is no skill, a skill not Alice's own,
// over the cap and for a name the team workspace has; it fails with the
// account skills' read, the file store and the read after it, leaving no
// blob behind.
func TestTeamSkills_GivingFailures(t *testing.T) {
	give := func(e *env, user int64, name string) error {
		_, err := e.c.GiveSkillToTeam(e.ctx, entity.GiveSkillToTeamRequest{WorkspaceID: alpha, UserID: uidStr(user), Name: name, TeamWorkspaceID: backendTW})
		return err
	}
	e := newEnv(t)
	e.giveOwn(alice, "deploy", 0, map[string]string{skillMD: md("deploy", "Own."), "a.md": "a"})
	e.giveOwn(alice, "linked", 1, nil)
	for _, tc := range []struct {
		name string
		user int64
		ok   func(error) bool
	}{
		{"Bob, from Alice's workspace", bob, func(err error) bool { return errors.Is(err, addon.ErrNotFound) }},
		{"Not OK!", alice, func(err error) bool { return isRefusal(err, http.StatusUnprocessableEntity, "lowercase") }},
		{"nope", alice, func(err error) bool { return errors.Is(err, addon.ErrNotFound) }},
		{"linked", alice, func(err error) bool {
			return isRefusal(err, http.StatusUnprocessableEntity, "linked into your account")
		}},
	} {
		name := tc.name
		if tc.user == bob {
			name = "deploy"
		}
		if err := give(e, tc.user, name); !tc.ok(err) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	e.acc.getErr = errBroken
	if err := give(e, alice, "deploy"); !errors.Is(err, errBroken) {
		t.Errorf("with the account's skill unread: %v", err)
	}
	e.acc.getErr = nil
	e.files.failSaveAt = 2
	if err := give(e, alice, "deploy"); !errors.Is(err, errBroken) {
		t.Errorf("with the store failing: %v", err)
	}
	e.files.failSaveAt = 0
	e.mustCreate("deploy")
	if err := give(e, alice, "deploy"); !isRefusal(err, http.StatusConflict, `already has a skill named "deploy"`) {
		t.Errorf("a name backend has: %v", err)
	}
	if len(e.teamBlobs()) != 1 || len(e.ownBlobs()) != 2 {
		t.Errorf("failed gifts left team blobs %v, own %v", e.teamBlobs(), e.ownBlobs())
	}

	// The skill, given, is gone by the time it is read back.
	e = newEnv(t)
	e.giveOwn(alice, "deploy", 0, map[string]string{skillMD: md("deploy", "Own.")})
	e.onChanged = func(string) { e.failStatement("query", "addon_teams_skills", 0) }
	if err := give(e, alice, "deploy"); !errors.Is(err, errBroken) {
		t.Errorf("with the given skill unread: %v", err)
	}
}
