// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

// The Teams add-on's team skills over the server's skill store, as the
// server wires them: each test reads and writes through both.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

// An agent's save of a new skill in a shared workspace makes it the team's:
// every workspace shared into the team workspace has it, it has no public
// links, and the change is sent to the team as the agent's.
func TestTeamSkills_AnAgentMakesOne(t *testing.T) {
	e := newTeamSkillEnv(t)
	rs := e.mustCreate(t, "deploy")
	if rs.Skill.TeamWorkspaceID != tkBackend || rs.Skill.TeamID != tkTeam || !rs.Skill.On || rs.File.Version != 1 || rs.File.Path != skill.FileName {
		t.Errorf("the new skill reads %+v", rs)
	}
	if e.events.line() != "team_skill_create agent 1" {
		t.Errorf("events: %s", e.events.line())
	}
	for _, b := range e.teamBlobs(t) {
		if !strings.HasPrefix(b, "t-") {
			t.Errorf("a team skill's blob is at %s, outside t-", b)
		}
	}
	for _, c := range []struct {
		ws   int64
		user string
	}{{skWS, skUserStr}, {skForgn, skOtherStr}} {
		got, err := e.ts.ListWorkspaceTeamSkills(e.ctx, teamentity.WorkspaceTeamSkillsRequest{WorkspaceID: c.ws, UserID: c.user})
		if err != nil || len(got.Skills) != 1 || !got.Skills[0].On || got.Skills[0].Clash || got.Skills[0].TeamWorkspaceName != "backend" ||
			len(got.TeamWorkspaces) != 1 || got.TeamWorkspaces[0] != (teamentity.TeamWorkspaceRef{ID: tkBackend, Name: "backend", TeamID: tkTeam, TeamName: "core"}) {
			t.Errorf("%d lists %+v (%v)", c.ws, got, err)
		}
	}
	f, err := e.ts.GetWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "deploy"})
	if err != nil || f.File.Content != md("deploy", "About deploy.") || f.File.Version != 1 || len(f.Skill.Files) != 1 || f.Skill.Files[0].URL != "" {
		t.Errorf("Bob reads %+v (%v)", f, err)
	}
	if got, err := e.ts.GetWorkspaceTeamSkill(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "deploy"}); err != nil || len(got.Files) != 1 {
		t.Errorf("Bob reads the skill as %+v (%v)", got, err)
	}
	// One of the account's own of the name, on here, wins it.
	e.save(t, skWS, "deploy", skill.FileName, md("deploy", "Mine."))
	got, _ := e.ts.ListWorkspaceTeamSkills(e.ctx, teamentity.WorkspaceTeamSkillsRequest{WorkspaceID: skWS, UserID: skUserStr})
	if !got.Skills[0].Clash {
		t.Error("an own skill of the same name is not flagged")
	}
}

// Writes to a team skill follow the version read, and every rule a skill
// file has; a refusal is written for the agent.
func TestTeamSkills_WritesAndTheirRefusals(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.mustCreate(t, "deploy")
	if rs, err := e.agentSave(skForgn, skOtherStr, "deploy", "notes.md", "n", nil); err != nil || rs.File.Version != 1 {
		t.Fatalf("Bob adding a file: %+v %v", rs, err)
	}
	_, err := e.agentSave(skWS, skUserStr, "deploy", "notes.md", "m", nil)
	wantSkillErr(t, err, crud.SkillConflict, "is shared with your team, so replacing skill://deploy/notes.md needs the version you read; it is now version 1")
	if rs, err := e.agentSave(skWS, skUserStr, "deploy", "notes.md", "m", ptr(1)); err != nil || rs.File.Version != 2 || rs.Skill.TeamWorkspaceID != tkBackend {
		t.Fatalf("Alice replacing on version 1: %+v %v", rs, err)
	}
	_, err = e.agentSave(skForgn, skOtherStr, "deploy", "notes.md", "o", ptr(1))
	wantSkillErr(t, err, crud.SkillConflict, "was saved by someone else after version 1; it is now version 2")
	if rs, err := e.agentSave(skWS, skUserStr, "deploy", "", md("deploy", "Changed."), ptr(1)); err != nil || rs.Skill.Description != "Changed." {
		t.Errorf("rewriting SKILL.md: %+v %v", rs, err)
	}
	if e.events.line() != "team_skill_create agent 1" {
		t.Errorf("file writes sent events: %s", e.events.line())
	}

	for name, c := range map[string]struct {
		ws          int64
		user        string
		skill, path string
		content     string
		kind        crud.SkillErrorKind
		want        string
	}{
		"a bad name":                     {skWS, skUserStr, "Bad Name", "", "x", crud.SkillInvalid, "name"},
		"a bad path":                     {skWS, skUserStr, "deploy", "../x", "x", crud.SkillInvalid, "path"},
		"a SKILL.md naming another":      {skWS, skUserStr, "deploy", "", md("other", "d"), crud.SkillInvalid, `names the skill "other", but it is being saved as "deploy"`},
		"a SKILL.md with no front":       {skWS, skUserStr, "deploy", "", "no frontmatter", crud.SkillInvalid, "frontmatter"},
		"a binary file":                  {skWS, skUserStr, "deploy", "bin.md", "a\x00b", crud.SkillInvalid, "not UTF-8 text"},
		"a file of a skill not yet made": {skWS, skUserStr, "fresh", "a.md", "x", crud.SkillInvalid, `skill "fresh" does not exist yet; save its SKILL.md first`},
	} {
		_, err := e.agentSave(c.ws, c.user, c.skill, c.path, c.content, nil)
		if kind, msg, ok := skillRefusal(err); !ok || kind != c.kind || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}

	old := skill.MaxFiles
	skill.MaxFiles = 2
	t.Cleanup(func() { skill.MaxFiles = old })
	_, err = e.agentSave(skWS, skUserStr, "deploy", "third.md", "x", nil)
	wantSkillErr(t, err, crud.SkillInvalid, `skill "deploy" already has 2 files, the limit`)

	// A workspace in no team workspace with the skill, or someone else's,
	// does not reach it.
	if _, err := e.agentSave(skWS2, skUserStr, "deploy", "x.md", "x", nil); err == nil {
		t.Error("beta, shared into docs, wrote backend's deploy")
	}
	if _, err := e.agentSave(skForgn, skUserStr, "deploy", "x.md", "x", nil); err == nil {
		t.Error("Alice wrote through Bob's workspace")
	}
}

// Past the cap, an agent is told to improve a skill instead; a name the team
// workspace has is a conflict.
func TestTeamSkills_TheCapAndTheName(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.maxSkills = 1
	e.mustCreate(t, "deploy")
	_, err := e.agentSave(skWS, skUserStr, "lint", "", md("lint", "d"), nil)
	wantSkillErr(t, err, crud.SkillInvalid, "already holds 1 skills, its limit: improve an existing skill instead of adding \"lint\", or ask the human to make room")
	e.maxSkills = 0
	_, err = e.ts.SaveTeamSkillFile(e.ctx, teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: e.member(skOther), Content: md("deploy", "again")})
	wantSkillErr(t, err, crud.SkillConflict, `the team workspace already has a skill named "deploy"`)
	if n := len(e.teamBlobs(t)); n != 1 {
		t.Errorf("refused creates left %d blobs, want deploy's alone", n)
	}
}

// Opting out is per workspace and sticks; an agent's delete opts out, and
// deletes the skill only when nobody is opted in.
func TestTeamSkills_OptingOutAndAgentsDeleting(t *testing.T) {
	e := newTeamSkillEnv(t)
	id := e.mustCreate(t, "deploy").Skill.ID
	e.agentSave(skWS, skUserStr, "deploy", "notes.md", "n", nil)

	off, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id})
	if err != nil || off.On || off.Name != "deploy" {
		t.Fatalf("opting alpha out: %+v %v", off, err)
	}
	_, err = e.agentSave(skWS, skUserStr, "deploy", "notes.md", "x", ptr(1))
	wantSkillErr(t, err, crud.SkillInvalid, `skill "deploy" is the team's, and this workspace is opted out of it`)
	_, err = e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "notes.md"})
	wantSkillErr(t, err, crud.SkillInvalid, "opted out")
	_, err = e.ts.DeleteWorkspaceTeamSkill(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"})
	wantSkillErr(t, err, crud.SkillInvalid, "opted out")
	on, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id, On: true})
	if err != nil || !on.On {
		t.Fatalf("opting back in: %+v %v", on, err)
	}
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS2, UserID: skUserStr, SkillID: id, On: true}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("opting beta into backend's skill: %v", err)
	}

	if ts, err := e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "notes.md"}); err != nil || ts.FileCount != 1 {
		t.Errorf("deleting notes.md: %+v %v", ts, err)
	}
	_, err = e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: skill.FileName})
	wantSkillErr(t, err, crud.SkillInvalid, "a skill cannot lose its SKILL.md")
	_, err = e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "../x"})
	wantSkillErr(t, err, crud.SkillInvalid, "path")

	rs, err := e.ts.DeleteWorkspaceTeamSkill(entity.WithOrigin(e.ctx, entity.OriginMCP), teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"})
	if err != nil || rs.Deleted {
		t.Fatalf("Alice's agent deleting deploy, with Bob opted in: %+v %v", rs, err)
	}
	rs, err = e.ts.DeleteWorkspaceTeamSkill(entity.WithOrigin(e.ctx, entity.OriginMCP), teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "deploy"})
	if err != nil || !rs.Deleted || len(e.teamBlobs(t)) != 0 {
		t.Errorf("Bob's agent deleting deploy last: %+v %v, blobs %v", rs, err, e.teamBlobs(t))
	}
	if want := "team_skill_create agent 1, team_skill_opt_out human 1, team_skill_opt_in human 1, team_skill_opt_out agent 1, team_skill_opt_out agent 1, team_skill_delete agent 1"; e.events.line() != want {
		t.Errorf("events\n %s\nwant\n %s", e.events.line(), want)
	}
	if _, err := e.ts.DeleteWorkspaceTeamSkill(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("deleting it again: %v", err)
	}
}

// Giving a skill moves it, with its content, to the team workspace: its
// account blobs go, and it keeps its id.
func TestTeamSkills_GivingOne(t *testing.T) {
	e := newTeamSkillEnv(t)
	own := e.save(t, skWS, "lint", skill.FileName, md("lint", "Lint it.")).Skill
	e.save(t, skWS, "lint", "rules.md", "no tabs")
	ts, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend})
	if err != nil || ts.ID != own.ID || ts.TeamWorkspaceID != tkBackend || !ts.On {
		t.Fatalf("giving lint: %+v %v", ts, err)
	}
	blobs := e.teamBlobs(t)
	if len(blobs) != 2 || !strings.HasPrefix(blobs[0], "t-") || !strings.HasPrefix(blobs[1], "t-") {
		t.Errorf("after the gift the blobs are %v, want lint's two under t-", blobs)
	}
	f, err := e.ts.GetWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "lint", Path: "rules.md"})
	if err != nil || f.File.Content != "no tabs" {
		t.Errorf("Bob reads the gift's rules as %+v (%v)", f, err)
	}
	if e.events.line() != "team_skill_give human 1" {
		t.Errorf("events: %s", e.events.line())
	}

	e.save(t, skWS, "deploy", skill.FileName, md("deploy", "Mine."))
	e.mustCreate(t, "build")
	e.save(t, skWS, "build", skill.FileName, md("build", "Mine too."))
	e.db.Create(&model.Skill{ID: 9100, UserID: skUser, Name: "linked", LinkedSkillID: own.ID, SourceType: "team"})
	for name, c := range map[string]struct {
		skill string
		tw    int64
		cap   int
		kind  crud.SkillErrorKind
		want  string
	}{
		"a link to a teammate's skill":  {"linked", tkBackend, 0, crud.SkillInvalid, "only a skill of your own can be given"},
		"a name the team workspace has": {"build", tkBackend, 0, crud.SkillConflict, `already has a skill named "build"`},
		"over the cap":                  {"deploy", tkBackend, 2, crud.SkillInvalid, "already holds 2 skills"},
	} {
		e.maxSkills = c.cap
		_, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: c.skill, TeamWorkspaceID: c.tw})
		if kind, msg, ok := skillRefusal(err); !ok || kind != c.kind || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	e.maxSkills = 0
	for name, req := range map[string]teamentity.GiveSkillToTeamRequest{
		"no such skill":                          {WorkspaceID: skWS, UserID: skUserStr, Name: "nope", TeamWorkspaceID: tkBackend},
		"a team workspace it is not shared into": {WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", TeamWorkspaceID: tkDocs},
		"someone else's workspace":               {WorkspaceID: skForgn, UserID: skUserStr, Name: "deploy", TeamWorkspaceID: tkBackend},
	} {
		if _, err := e.ts.GiveSkillToTeam(e.ctx, req); err == nil {
			t.Errorf("%s was given", name)
		}
	}
	if _, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "Bad Name", TeamWorkspaceID: tkBackend}); err == nil {
		t.Error("a bad name was given")
	}
	// Refused gifts leave no copies behind: deploy's and build's own blobs,
	// and the team's lint and build.
	if n := e.blobs(t); n != 5 {
		t.Errorf("after the refusals there are %d blobs, want 5: %v", n, e.teamBlobs(t))
	}
}

// From the team's page a member reads and writes the team's skills, and
// deletes one for everyone; nobody outside the team, and no other team
// workspace's path, reaches them.
func TestTeamSkills_TheTeamsPage(t *testing.T) {
	e := newTeamSkillEnv(t)
	created, err := e.ts.SaveTeamSkillFile(e.ctx, teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: e.member(skOther), Content: md("deploy", "Ship.")})
	if err != nil || created.Skill.Name != "deploy" || created.Skill.TeamID != tkTeam {
		t.Fatalf("Bob creating deploy: %+v %v", created, err)
	}
	id := created.Skill.ID
	at := e.member(skUser)
	at.SkillID = id
	list, err := e.ts.ListTeamSkills(e.ctx, e.member(skUser))
	if err != nil || len(list) != 1 || list[0].ID != id || !list[0].On {
		t.Errorf("Alice lists %+v (%v)", list, err)
	}
	at.Path = "guide.md"
	if rs, err := e.ts.SaveTeamSkillFile(e.ctx, teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: at, Content: "g"}); err != nil || rs.File.Version != 1 {
		t.Fatalf("Alice adding guide.md: %+v %v", rs, err)
	}
	got, err := e.ts.GetTeamSkill(e.ctx, at)
	if err != nil || len(got.Files) != 2 || got.Files[1].Version != 1 {
		t.Errorf("Alice reads %+v (%v)", got, err)
	}
	f, err := e.ts.GetTeamSkillFile(e.ctx, at)
	if err != nil || f.File.Content != "g" {
		t.Errorf("Alice reads guide.md as %+v (%v)", f, err)
	}
	at.Path = ""
	if f, err := e.ts.GetTeamSkillFile(e.ctx, at); err != nil || f.File.Path != skill.FileName {
		t.Errorf("no path reads %+v (%v), want SKILL.md", f, err)
	}
	at.Path = "guide.md"
	if ts, err := e.ts.DeleteTeamSkillFile(e.ctx, at); err != nil || ts.FileCount != 1 {
		t.Errorf("deleting guide.md: %+v %v", ts, err)
	}

	for name, req := range map[string]teamentity.SaveTeamSkillFileRequest{
		"a new skill from another file":   {TeamSkillsRequest: teamentity.TeamSkillsRequest{UserID: skUser, TeamID: tkTeam, TeamWorkspaceID: tkBackend, Path: "a.md"}, Content: "x"},
		"a new skill with no frontmatter": {TeamSkillsRequest: e.member(skUser), Content: "x"},
	} {
		if _, err := e.ts.SaveTeamSkillFile(e.ctx, req); err == nil || !isSkillRefusal(err) {
			t.Errorf("%s: %v", name, err)
		}
	}

	outsider := at
	outsider.UserID = skUser + 99
	wrongTW := at
	wrongTW.TeamWorkspaceID = tkDocs
	for name, req := range map[string]teamentity.TeamSkillsRequest{"someone outside the team": outsider, "another team workspace's path": wrongTW} {
		if _, err := e.ts.GetTeamSkill(e.ctx, req); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s reads it: %v", name, err)
		}
		if _, err := e.ts.GetTeamSkillFile(e.ctx, req); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s reads a file: %v", name, err)
		}
		if _, err := e.ts.SaveTeamSkillFile(e.ctx, teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: req, Content: "x"}); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s writes a file: %v", name, err)
		}
		if _, err := e.ts.DeleteTeamSkillFile(e.ctx, req); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s deletes a file: %v", name, err)
		}
		if err := e.ts.DeleteTeamSkill(e.ctx, req); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s deletes it: %v", name, err)
		}
	}
	if _, err := e.ts.ListTeamSkills(e.ctx, outsider); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("an outsider lists them: %v", err)
	}

	if err := e.ts.DeleteTeamSkill(e.ctx, at); err != nil || e.blobs(t) != 0 {
		t.Errorf("Alice deleting deploy: %v, %d blobs left", err, e.blobs(t))
	}
	if want := "team_skill_create human 1, team_skill_delete human 1"; e.events.line() != want {
		t.Errorf("events %s, want %s", e.events.line(), want)
	}
}

// A member lists a repository's skills for a team workspace as for an
// account: the importer lists, and nothing is stored.
func TestTeamSkills_ImportList(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.importer.res = &skillimport.Result{Repo: "obra/superpowers", TooLarge: true, Candidates: []skillimport.Candidate{{Name: "big", Path: "skills/big"}}}
	rs, err := e.ts.ImportTeamSkills(e.ctx, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skOther), URL: "u", List: true})
	if err != nil || !e.importer.listed || len(rs.Imported) != 0 || len(rs.Candidates) != 1 || !rs.TooLarge {
		t.Fatalf("the listing gave %+v (%v)", rs, err)
	}
}

// A member imports into a team workspace as into an account: a name it has
// is skipped unless overwritten, and one that cannot be saved is reported.
func TestTeamSkills_Import(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.mustCreate(t, "deploy")
	res := githubResult(importedSkill("deploy", "Imported deploy."), importedSkill("review", "Review it.", skillimport.File{Path: "checklist.md", Content: []byte("c")}))
	res.Candidates = []skillimport.Candidate{{Name: "big", Path: "skills/big", SkillBytes: 9}}
	e.importer.res = res
	req := teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skOther), URL: "https://github.com/obra/superpowers"}
	rs, err := e.ts.ImportTeamSkills(e.ctx, req)
	if err != nil || len(rs.Imported) != 1 || rs.Imported[0].Name != "review" || rs.Imported[0].TeamWorkspaceID != tkBackend || rs.Imported[0].FileCount != 2 ||
		len(rs.Skipped) != 2 || !strings.Contains(rs.Skipped[1].Reason, "already has a skill with this name") || len(rs.Candidates) != 1 || rs.SourceRepo != "obra/superpowers" {
		t.Fatalf("the import gave %+v (%v)", rs, err)
	}
	req.Overwrite = true
	rs, err = e.ts.ImportTeamSkills(e.ctx, req)
	if err != nil || len(rs.Imported) != 2 {
		t.Fatalf("the overwrite gave %+v (%v)", rs, err)
	}
	f, _ := e.ts.GetWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"})
	if f.Skill.SourceType != skillSourceGitHub || f.File.Content != md("deploy", "Imported deploy.") {
		t.Errorf("the overwritten deploy reads %+v", f)
	}
	if want := "team_skill_create agent 1, team_skill_create human 1"; e.events.line() != want {
		t.Errorf("events %s, want %s", e.events.line(), want)
	}

	// One that cannot be saved is reported; the rest go on.
	e.maxSkills = 2
	e.importer.res = githubResult(importedSkill("lint", "Lint."))
	req.Overwrite = false
	rs, err = e.ts.ImportTeamSkills(e.ctx, req)
	if err != nil || len(rs.Imported) != 0 || !strings.Contains(rs.Skipped[len(rs.Skipped)-1].Reason, "could not be saved; try the import again: the team workspace already holds 2 skills") {
		t.Errorf("an import over the cap gave %+v (%v)", rs, err)
	}

	for _, c := range []struct {
		name  string
		setup func()
		req   teamentity.ImportTeamSkillsRequest
		check func(error) bool
	}{
		{"too many chosen", func() {}, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u", Skills: make([]string, skillimport.MaxSelected+1)},
			func(err error) bool { return isSkillRefusal(err) }},
		{"someone outside the team", func() {}, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: teamentity.TeamSkillsRequest{UserID: 7, TeamID: tkTeam, TeamWorkspaceID: tkBackend}, URL: "u"},
			func(err error) bool { return errors.Is(err, base.ErrNotFound) }},
		{"a link that is not a repository", func() { e.importer.err = skillimport.ErrInvalidURL }, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"},
			func(err error) bool { kind, _, ok := skillRefusal(err); return ok && kind == crud.SkillInvalid }},
		{"GitHub down", func() { e.importer.err = errors.New("timeout") }, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"},
			func(err error) bool { kind, _, ok := skillRefusal(err); return ok && kind == crud.SkillUpstream }},
		{"rate limited", func() { e.importer.err = nil; e.limiter.deny = true }, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"},
			func(err error) bool { return err != nil && err.Error() == "rate limit exceeded" }},
		{"no importer", func() { e.limiter.deny = false; e.noImporter() }, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"},
			func(err error) bool { kind, _, ok := skillRefusal(err); return ok && kind == crud.SkillUpstream }},
	} {
		c.setup()
		if _, err := e.ts.ImportTeamSkills(e.ctx, c.req); !c.check(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A blob that cannot be written stops the write before any row, and one
// written for a refused change is removed.
func TestTeamSkills_StorageFailures(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.mustCreate(t, "deploy")
	e.save(t, skWS, "lint", skill.FileName, md("lint", "Lint."))
	before := e.blobs(t)
	e.files.Service = &failingStorage{Service: e.disk}
	if _, err := e.agentSave(skWS, skUserStr, "fresh", "", md("fresh", "d"), nil); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("creating with storage failing: %v", err)
	}
	if _, err := e.agentSave(skWS, skUserStr, "deploy", "a.md", "x", nil); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("adding a file with storage failing: %v", err)
	}
	if _, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("giving with storage failing: %v", err)
	}
	e.importer.res = githubResult(importedSkill("review", "R.", skillimport.File{Path: "b.md", Content: []byte("b")}))
	e.files.Service = &failingStorage{Service: e.disk, failAfter: 1}
	if rs, err := e.ts.ImportTeamSkills(e.ctx, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"}); err != nil || len(rs.Imported) != 0 {
		t.Errorf("importing with storage failing on the second file: %+v %v", rs, err)
	}
	if n := e.blobs(t); n != before {
		t.Errorf("failed writes left %d blobs, want %d", n, before)
	}

	// A file whose blob is gone fails its read, and its gift.
	e.files.Service = e.disk
	var f teammodel.TeamSkillFile
	e.db.Where("path = ?", skill.FileName).Joins("JOIN addon_teams_skills ON addon_teams_skills.id = addon_teams_skill_files.skill_id AND addon_teams_skills.name = ?", "deploy").First(&f)
	if err := e.files.Delete(f.StorageID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ts.GetWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"}); err == nil {
		t.Error("a file with no blob was read")
	}
	var own model.SkillFile
	e.db.Where("skill_files.path = ?", skill.FileName).Joins("JOIN skills ON skills.id = skill_files.skill_id AND skills.name = ?", "lint").First(&own)
	_ = e.files.Delete(own.StorageID)
	if _, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend}); err == nil || !strings.Contains(err.Error(), "copy skill file") {
		t.Errorf("giving a skill with a blob gone: %v", err)
	}
}

// Each read and write fails with the statement under it, and a workspace
// that is not the caller's, or a name that is not one, is refused first.
func TestTeamSkills_Failures(t *testing.T) {
	type call func(e *teamSkillEnv) error
	alpha := func(name, path string) teamentity.WorkspaceTeamSkillRequest {
		return teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: name, Path: path}
	}
	theirs := teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skUserStr, Name: "deploy"}
	list := func(e *teamSkillEnv) error {
		_, err := e.ts.ListWorkspaceTeamSkills(e.ctx, teamentity.WorkspaceTeamSkillsRequest{WorkspaceID: skWS, UserID: skUserStr})
		return err
	}
	getSkill := func(req teamentity.WorkspaceTeamSkillRequest) call {
		return func(e *teamSkillEnv) error { _, err := e.ts.GetWorkspaceTeamSkill(e.ctx, req); return err }
	}
	getFile := func(req teamentity.WorkspaceTeamSkillRequest) call {
		return func(e *teamSkillEnv) error { _, err := e.ts.GetWorkspaceTeamSkillFile(e.ctx, req); return err }
	}
	set := func(e *teamSkillEnv) error {
		_, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: e.deployID, On: true})
		return err
	}
	give := func(e *teamSkillEnv) error {
		_, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend})
		return err
	}
	member := func(e *teamSkillEnv) teamentity.TeamSkillsRequest {
		r := e.member(skUser)
		r.SkillID = e.deployID
		return r
	}
	injected := func(err error) bool { return err != nil && strings.Contains(err.Error(), "injected") }
	notFound := func(err error) bool {
		return errors.Is(err, base.ErrNotFound) || (err != nil && strings.Contains(err.Error(), "not found"))
	}
	invalid := func(err error) bool { kind, _, ok := skillRefusal(err); return ok && kind == crud.SkillInvalid }
	for _, c := range []struct {
		name   string
		fail   func(e *teamSkillEnv)
		run    call
		expect func(error) bool
	}{
		{"listing from someone else's workspace", nil, func(e *teamSkillEnv) error {
			_, err := e.ts.ListWorkspaceTeamSkills(e.ctx, teamentity.WorkspaceTeamSkillsRequest{WorkspaceID: skForgn, UserID: skUserStr})
			return err
		}, notFound},
		{"listing the team skills", func(e *teamSkillEnv) { failTeamSQL(e.db, "row", "addon_teams_skill_choices", 0) }, list, injected},
		{"listing the account's own", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "workspace_skills", 0) }, list, injected},
		{"listing the team workspaces", func(e *teamSkillEnv) { failTeamSQL(e.db, "row", "team_name", 0) }, list, injected},
		{"reading through someone else's workspace", nil, getSkill(theirs), notFound},
		{"reading a bad name", nil, getSkill(alpha("Bad Name", "")), invalid},
		{"reading no such skill", nil, getSkill(alpha("nope", "")), notFound},
		{"listing a skill's files", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "skill_files", 0) }, getSkill(alpha("deploy", "")), injected},
		{"reading a file of no such skill", nil, getFile(alpha("nope", "")), notFound},
		{"reading a bad path", nil, getFile(alpha("deploy", "../x")), invalid},
		{"reading no such file", nil, getFile(alpha("deploy", "nope.md")), notFound},
		{"listing the files read with", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "skill_files", 1) }, getFile(alpha("deploy", "")), injected},
		{"saving through someone else's workspace", nil, func(e *teamSkillEnv) error {
			_, err := e.agentSave(skForgn, skUserStr, "deploy", "", "x", nil)
			return err
		}, notFound},
		{"saving a bad name", nil, func(e *teamSkillEnv) error {
			_, err := e.agentSave(skWS, skUserStr, "Bad Name", "", "x", nil)
			return err
		}, invalid},
		{"finding the skill to save", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "addon_teams_skill_choices", 0) }, func(e *teamSkillEnv) error {
			_, err := e.agentSave(skWS, skUserStr, "deploy", "a.md", "x", nil)
			return err
		}, injected},
		{"finding the file to save", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "addon_teams_skill_files", 0) }, func(e *teamSkillEnv) error {
			_, err := e.agentSave(skWS, skUserStr, "deploy", "a.md", "x", nil)
			return err
		}, injected},
		{"deleting a file of no such skill", nil, func(e *teamSkillEnv) error {
			_, err := e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, alpha("nope", "a.md"))
			return err
		}, notFound},
		{"setting a choice in someone else's workspace", nil, func(e *teamSkillEnv) error {
			_, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skUserStr, SkillID: e.deployID})
			return err
		}, notFound},
		{"reading the choice back", func(e *teamSkillEnv) { failTeamSQL(e.db, "row", "addon_teams_skill_choices", 0) }, set, injected},
		{"reading the account's own back", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "workspace_skills", 0) }, set, injected},
		{"a skill deleted as it is set", func(e *teamSkillEnv) {
			done := false
			_ = e.db.Callback().Row().Before("gorm:row").Register("test:team-race", func(tx *gorm.DB) {
				if !done && tx.Statement.Table == "addon_teams_skills" {
					done = true
					e.db.Exec("DELETE FROM addon_teams_skills WHERE id = ?", e.deployID)
				}
			})
		}, set, notFound},
		{"giving from someone else's workspace", nil, func(e *teamSkillEnv) error {
			_, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skForgn, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend})
			return err
		}, notFound},
		{"listing the files given", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "skill_files", 0) }, give, injected},
		{"reading the gift back", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "addon_teams_skill_choices", 0) }, give, injected},
		{"listing a team skill's files", func(e *teamSkillEnv) { failTeamSQL(e.db, "query", "addon_teams_skill_files", 0) }, func(e *teamSkillEnv) error {
			_, err := e.ts.GetTeamSkill(e.ctx, member(e))
			return err
		}, injected},
		{"deleting a team skill", func(e *teamSkillEnv) { failDeletesOn(e.db, "addon_teams_skill_files") }, func(e *teamSkillEnv) error {
			return e.ts.DeleteTeamSkill(e.ctx, member(e))
		}, injected},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newTeamSkillEnv(t)
			e.deployID = e.mustCreate(t, "deploy").Skill.ID
			e.save(t, skWS, "lint", skill.FileName, md("lint", "Lint."))
			if c.fail != nil {
				c.fail(e)
			}
			if err := c.run(e); !c.expect(err) {
				t.Errorf("got %v", err)
			}
		})
	}
}

// A change to an imported team skill marks it changed since.
func TestTeamSkills_AChangedImportIsMarked(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.importer.res = githubResult(importedSkill("review", "Review it."))
	if _, err := e.ts.ImportTeamSkills(e.ctx, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "u"}); err != nil {
		t.Fatal(err)
	}
	rs, err := e.agentSave(skWS, skUserStr, "review", "notes.md", "n", nil)
	if err != nil || !rs.Skill.LocallyModified || rs.Skill.SourceType != skillSourceGitHub {
		t.Errorf("a change to an import reads %+v (%v)", rs.Skill, err)
	}
}

// importProgress records what an import's progress was told, as
// "done/total".
type importProgress []string

func (l *importProgress) tell(done, total int) { *l = append(*l, fmt.Sprintf("%d/%d", done, total)) }

func (l importProgress) String() string { return strings.Join(l, " ") }

// A team import tells its progress as an account's does: the files it will
// save, those of a skill skipped for its name left out, then each stored.
func TestTeamSkills_ImportTellsItsProgress(t *testing.T) {
	e := newTeamSkillEnv(t)
	e.mustCreate(t, "deploy")
	e.importer.res = githubResult(importedSkill("deploy", "Theirs."), importedSkill("review", "Review it.", skillimport.File{Path: "checklist.md", Content: []byte("c")}))
	var log importProgress
	req := teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skOther), URL: "u", Progress: log.tell}
	if _, err := e.ts.ImportTeamSkills(e.ctx, req); err != nil {
		t.Fatal(err)
	}
	if log.String() != "0/2 1/2 2/2" {
		t.Errorf("progress %s", log)
	}
}

// A member imports into a team workspace from GitLab with their own
// connection, and a change to the import marks it changed since.
func TestTeamSkills_ImportFromGitLab(t *testing.T) {
	app := &fakeGitLabApp{}
	e := newTeamSkillEnv(t, func(e *teamSkillEnv) { e.params.GitLabApp, e.params.TokenKey = app, testTokenKey })
	if _, err := e.c.ConnectGitLab(e.ctx, entity.ConnectGitLabRequest{UserID: skUserStr, Code: "c", State: fmt.Sprintf("state-%d", skUser)}); err != nil {
		t.Fatal(err)
	}
	e.importer.res = gitlabResult(importedSkill("review", "Review it."))
	rs, err := e.ts.ImportTeamSkills(e.ctx, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "https://gitlab.example/grp/sub/proj"})
	if err != nil || len(rs.Imported) != 1 || rs.Imported[0].SourceType != skillSourceGitLab || e.importer.token != "a1" {
		t.Fatalf("import: %+v, %v, token %q", rs, err, e.importer.token)
	}
	saved, err := e.agentSave(skWS, skUserStr, "review", "notes.md", "n", nil)
	if err != nil || !saved.Skill.LocallyModified {
		t.Errorf("a change to a GitLab import reads %+v (%v)", saved, err)
	}
}

// The audit lines of writes to team skills: each names the action, who did
// it from where, and the ids it touched, and never the content.

// contentAudit is the log, captured while a test runs.
type contentAudit struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (a *contentAudit) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.buf.Write(p)
}

func captureContentAudit(t *testing.T) *contentAudit {
	t.Helper()
	a := &contentAudit{}
	old := zlog.Logger
	zlog.Logger = zerolog.New(a)
	t.Cleanup(func() { zlog.Logger = old })
	return a
}

// lines is every audit line of action, in order.
func (a *contentAudit) lines(t *testing.T, action audit.Action) []map[string]any {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []map[string]any
	for _, raw := range bytes.Split(a.buf.Bytes(), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("a log line is not JSON: %s", raw)
		}
		if m["audit"] == float64(1) && m["action"] == string(action) {
			out = append(out, m)
		}
	}
	return out
}

// want checks the one audit line of action, or its nth with at, has the
// fields want names, with those values.
func (a *contentAudit) want(t *testing.T, action audit.Action, want map[string]any, at ...int) {
	t.Helper()
	lines := a.lines(t, action)
	i := 0
	if len(at) > 0 {
		i = at[0]
	} else if len(lines) != 1 {
		t.Errorf("%d %s lines, want 1: %v", len(lines), action, lines)
		return
	}
	if i >= len(lines) {
		t.Errorf("%d %s lines, want line %d", len(lines), action, i)
		return
	}
	for k, v := range want {
		if got := lines[i][k]; got != v {
			t.Errorf("%s line %d: %s is %v, want %v (line %v)", action, i, k, got, v, lines[i])
		}
	}
	if lines[i]["outcome"] != "success" {
		t.Errorf("%s line %d: outcome %v, want success", action, i, lines[i]["outcome"])
	}
}

// only is the one audit line written since the last, which must be of
// action and carry every field of want.
func (a *contentAudit) only(t *testing.T, action audit.Action, want map[string]any) {
	t.Helper()
	var n int
	a.mu.Lock()
	for _, raw := range bytes.Split(a.buf.Bytes(), []byte("\n")) {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil && m["audit"] == float64(1) {
			n++
		}
	}
	a.mu.Unlock()
	if n != 1 {
		t.Fatalf("wrote %d audit lines, want one %s: %s", n, action, a.buf.String())
	}
	a.want(t, action, want)
	a.mu.Lock()
	a.buf.Reset()
	a.mu.Unlock()
}

// never fails when any line holds one of the texts: content, which only its
// ids should stand for.
func (a *contentAudit) never(t *testing.T, texts ...string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range texts {
		if bytes.Contains(a.buf.Bytes(), []byte(s)) {
			t.Errorf("the log holds %q, content that must stay out of it", s)
		}
	}
}

// asUser is a person's request to the REST API.
func asUser(ctx context.Context) context.Context {
	return audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: skUserStr, IP: "203.0.113.7"})
}

// asAgent is an agent's call through its workspace's MCP server.
func asAgent(ctx context.Context) context.Context {
	return audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: skUserStr})
}

func b62(id int64) string { return monoflake.ID(id).String() }

var byContentUser = map[string]any{"actor": audit.ActorUser, "request_source": audit.RequestSourceAPI, "user_id": skUserStr, "ip": "203.0.113.7"}

func with(from map[string]any, more map[string]any) map[string]any {
	out := make(map[string]any, len(from)+len(more))
	for k, v := range from {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func TestAudit_TeamSkillWrites(t *testing.T) {
	e := newTeamSkillEnv(t)
	log := captureContentAudit(t)
	e.ctx = asAgent(context.Background())
	team := map[string]any{"team_id": b62(tkTeam), "team_workspace_id": b62(tkBackend)}
	byAgent := with(team, map[string]any{"actor": audit.ActorAgent, "request_source": audit.RequestSourceMCP, "user_id": skUserStr, "workspace_id": b62(skWS)})

	id := e.mustCreate(t, "deploy").Skill.ID
	log.want(t, teamentity.AuditTeamWorkspaceSkillFileSave, with(byAgent, map[string]any{"skill_id": b62(id), "skill_name": "deploy", "path": "SKILL.md", "created": true}), 0)
	if _, err := e.agentSave(skWS, skUserStr, "deploy", "notes.md", "the notes", nil); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillFileSave, with(byAgent, map[string]any{"path": "notes.md", "created": false}), 1)
	if _, err := e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "notes.md"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillFileDelete, with(byAgent, map[string]any{"skill_id": b62(id), "path": "notes.md"}), 0)

	e.ctx = asUser(context.Background())
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditWorkspaceTeamSkillUpdate, with(byContentUser, map[string]any{"team_id": b62(tkTeam), "skill_id": b62(id), "workspace_id": b62(skWS), "on": false}))
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id, On: true}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditWorkspaceTeamSkillUpdate, map[string]any{"on": true}, 1)

	// From the team's page, no workspace acts.
	page := e.member(skUser)
	page.SkillID, page.Path = id, "more.md"
	if _, err := e.ts.SaveTeamSkillFile(e.ctx, teamentity.SaveTeamSkillFileRequest{TeamSkillsRequest: page, Content: "page text"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillFileSave, with(byContentUser, with(team, map[string]any{"skill_id": b62(id), "path": "more.md", "created": false, "workspace_id": nil})), 2)
	if _, err := e.ts.DeleteTeamSkillFile(e.ctx, page); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillFileDelete, with(byContentUser, with(team, map[string]any{"skill_id": b62(id), "path": "more.md", "workspace_id": nil})), 1)

	e.importer.res = githubResult(importedSkill("review", "Review it."))
	rs, err := e.ts.ImportTeamSkills(e.ctx, teamentity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "https://github.com/obra/superpowers"})
	if err != nil || len(rs.Imported) != 1 {
		t.Fatalf("the import gave %+v, %v", rs, err)
	}
	review := rs.Imported[0].ID
	log.want(t, teamentity.AuditTeamWorkspaceSkillImport, with(byContentUser, with(team, map[string]any{"skill_id": b62(review), "skill_name": "review", "source_repo": "obra/superpowers", "replaced": false})))
	del := e.member(skUser)
	del.SkillID = review
	if err := e.ts.DeleteTeamSkill(e.ctx, del); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillDelete, with(byContentUser, with(team, map[string]any{"skill_id": b62(review), "skill_name": "review", "whole": true, "workspace_id": nil})), 0)

	// An agent deleting it opts its workspace out; the last one deletes it.
	e.ctx = asAgent(context.Background())
	if _, err := e.ts.DeleteWorkspaceTeamSkill(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillDelete, with(byAgent, map[string]any{"skill_id": b62(id), "whole": false}), 1)
	if _, err := e.ts.DeleteWorkspaceTeamSkill(e.ctx, teamentity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillDelete, map[string]any{"skill_id": b62(id), "workspace_id": b62(skForgn), "whole": true}, 2)

	e.ctx = asUser(context.Background())
	own := e.save(t, skWS, "lint", "SKILL.md", md("lint", "Lint it.")).Skill
	if _, err := e.ts.GiveSkillToTeam(e.ctx, teamentity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamWorkspaceSkillGive, with(byContentUser, with(team, map[string]any{"skill_id": b62(own.ID), "skill_name": "lint", "workspace_id": b62(skWS)})))
	log.never(t, "the notes", "page text", "Review it.", "Lint it.")
	if strings.Contains(log.buf.String(), `"content"`) {
		t.Error("a line has a content field")
	}
}
