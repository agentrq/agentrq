// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/audit"
)

// An agent's save of a new skill in a shared workspace makes it the team's:
// every workspace shared into the team workspace has it, it has no public
// links, and the team's open pages are told.
func TestServer_AnAgentMakesATeamSkill(t *testing.T) {
	s := serve(t, serving{})
	alices, bobs, davesPage := s.open(alice), s.open(bob), s.open(dave)
	if text := s.save(alpha, "skill://deploy", md("deploy", "Ship it."), 0); !strings.Contains(text, "in team workspace backend, version 1") {
		t.Errorf("the save answered %s", text)
	}
	for _, p := range []*page{alices, bobs} {
		if e := p.wait("team.skill.created@core"); at(e[0].Payload, "id") != s.teamSkillID("deploy") {
			t.Errorf("the page was told of %v", e)
		}
	}
	s.wantCounted() // an agent's change is its tool call's count
	s.wantBlobs("after the save", 1, 0)
	for ws, user := range map[int64]int64{alpha: alice, theirs: bob} {
		got := s.ok(user, "GET", "/workspaces/"+b62(ws)+"/team-skills", "")
		if k := at(got, "skills", 0); at(k, "name") != "deploy" || at(k, "on") != true || at(k, "clash") != false || at(k, "teamWorkspaceName") != "backend" || at(got, "skills", 1) != nil {
			t.Errorf("%d lists the skills %v", ws, got)
		}
		if tw := at(got, "teamWorkspaces", 0); at(tw, "id") != b62(backend) || at(tw, "name") != "backend" || at(tw, "teamId") != b62(core) || at(tw, "teamName") != "core" {
			t.Errorf("%d lists the team workspaces %v", ws, got)
		}
	}
	if text, refused := s.tool(theirs, "load", map[string]any{"uri": "skill://deploy"}); refused || !strings.Contains(text, md("deploy", "Ship it.")) || !strings.Contains(text, "this file is version 1") {
		t.Errorf("Bob's agent reads %v %s", refused, text)
	}
	if k := at(s.ok(bob, "GET", skillsPath(backend, "/"+s.teamSkillID("deploy")), ""), "skill"); at(k, "files", 0, "path") != "SKILL.md" || at(k, "files", 0, "url") != nil || at(k, "files", 1) != nil {
		t.Errorf("Bob reads the skill as %v", k)
	}

	// One of the account's own of the name, on here, wins it.
	s.keep(gamma, "skill://deploy", md("deploy", "Mine."))
	s.ok(alice, "PATCH", "/workspaces/"+b62(alpha)+"/skills/deploy", `{"enabled":true}`)
	if got := s.ok(alice, "GET", "/workspaces/"+b62(alpha)+"/team-skills", ""); at(got, "skills", 0, "clash") != true {
		t.Errorf("an own skill of the same name is not flagged: %v", got)
	}

	// Dave, in another team, was told nothing: his page's first news is his.
	s.ok(dave, "POST", "/teams/"+b62(ops)+"/team-workspaces/"+b62(infra)+"/skills", `{"content":`+quoted(md("infra", "Daves."))+`}`)
	davesPage.wait("team.skill.created@ops")
}

// Writes to a team skill follow the version read, and every rule a skill
// file has; a refusal is written for the agent.
func TestServer_TeamSkillWritesAndTheirRefusals(t *testing.T) {
	s := serve(t, serving{config: map[string]string{"skills": "maxFiles: 2\n"}})
	bobs := s.open(bob)
	s.save(alpha, "skill://deploy", md("deploy", "Ship it."), 0)
	bobs.wait("team.skill.created@core")
	const notes = "skill://deploy/notes.md"
	s.save(theirs, notes, "n", 0)
	s.refusesTool(alpha, "save", saving(notes, "m", 0), "is shared with your team, so replacing skill://deploy/notes.md needs the version you read; it is now version 1")
	if text := s.save(alpha, notes, "m", 1); !strings.Contains(text, "version 2") {
		t.Errorf("Alice replacing on version 1: %s", text)
	}
	s.refusesTool(theirs, "save", saving(notes, "o", 1), "was saved by someone else after version 1; it is now version 2")
	s.save(alpha, "skill://deploy", md("deploy", "Changed."), 1)
	if got := at(s.teamSkill("deploy"), "description"); got != "Changed." {
		t.Errorf("a rewritten SKILL.md describes it as %v", got)
	}

	for name, c := range map[string]struct{ uri, content, want string }{
		"a bad name":                     {"skill://Bad Name", "x", "name"},
		"a bad path":                     {"skill://deploy/../x", "x", "path"},
		"a SKILL.md naming another":      {"skill://deploy", md("other", "d"), `names the skill "other", but it is being saved as "deploy"`},
		"a SKILL.md with no front":       {"skill://deploy", "no frontmatter", "frontmatter"},
		"a binary file":                  {"skill://deploy/bin.md", "a\x00b", "not UTF-8 text"},
		"a file of a skill not yet made": {"skill://fresh/a.md", "x", `skill "fresh" does not exist yet; save its SKILL.md first`},
		"a file past the most":           {"skill://deploy/third.md", "x", `skill "deploy" already has 2 files, the limit`},
	} {
		t.Run(name, func(*testing.T) { s.refusesTool(alpha, "save", saving(c.uri, c.content, 0), c.want) })
	}
	// beta, shared into docs, does not reach backend's.
	s.refusesTool(beta, "save", saving("skill://deploy/x.md", "x", 0), `skill "deploy" does not exist yet`)
	s.wantBlobs("after the refusals", 2, 0)
	// A page is told of a skill, not of each of its files.
	s.save(theirs, "skill://last", md("last", "d"), 0)
	bobs.wait("team.skill.created@core")
}

// Past the cap, an agent is told to improve a skill instead; a name the team
// workspace has is a conflict.
func TestServer_TheTeamSkillCapAndName(t *testing.T) {
	s := serve(t, serving{config: map[string]string{Block: "maxSkillsPerWorkspace: 2\n"}})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.refuses(bob, "POST", skillsPath(backend, ""), `{"content":`+quoted(md("deploy", "again"))+`}`, http.StatusConflict, `the team workspace already has a skill named "deploy"`)
	s.save(alpha, "skill://build", md("build", "d"), 0)
	s.refusesTool(alpha, "save", saving("skill://lint", md("lint", "d"), 0),
		`already holds 2 skills, its limit: improve an existing skill instead of adding "lint", or ask the human to make room`)
	s.wantBlobs("after the refused creates", 2, 0)
}

// Opting out is per workspace and sticks; an agent's delete opts out, and
// deletes the skill only when nobody is opted in.
func TestServer_OptingOutOfATeamSkill(t *testing.T) {
	s := serve(t, serving{})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.save(alpha, "skill://deploy/notes.md", "n", 0)
	bobs := s.open(bob)
	choice := "/workspaces/" + b62(alpha) + "/team-skills/" + s.teamSkillID("deploy")
	deploy, notes := map[string]any{"uri": "skill://deploy"}, map[string]any{"uri": "skill://deploy/notes.md"}

	if off := s.ok(alice, "PUT", choice, `{"on":false}`); at(off, "skill", "on") != false || at(off, "skill", "name") != "deploy" {
		t.Errorf("opting alpha out answered %v", off)
	}
	bobs.wait("team.skill.optedOut@core")
	const out = `skill "deploy" is the team's, in team workspace "backend", and this workspace is opted out of it`
	s.refusesTool(alpha, "save", saving("skill://deploy/notes.md", "x", 1), out)
	s.refusesTool(alpha, "delete", notes, "opted out")
	s.refusesTool(alpha, "delete", deploy, "opted out")
	if on := s.ok(alice, "PUT", choice, `{"on":true}`); at(on, "skill", "on") != true {
		t.Errorf("opting back in answered %v", on)
	}
	bobs.wait("team.skill.optedIn@core")
	s.wantCounted(teamentity.CountTeamSkillOptOut, teamentity.CountTeamSkillOptIn)
	s.refuses(alice, "PUT", strings.Replace(choice, b62(alpha), b62(beta), 1), `{"on":true}`, http.StatusNotFound, "")

	if text, refused := s.tool(alpha, "delete", notes); refused || at(s.teamSkill("deploy"), "fileCount") != float64(1) {
		t.Errorf("deleting notes.md: %s, leaving %v", text, s.teamSkill("deploy"))
	}
	s.refusesTool(alpha, "delete", map[string]any{"uri": "skill://deploy/SKILL.md"}, "a skill cannot lose its SKILL.md")
	s.refusesTool(alpha, "delete", map[string]any{"uri": "skill://deploy/../x"}, "path")

	if text, refused := s.tool(alpha, "delete", deploy); refused || !strings.Contains(text, "the workspaces still opted in keep it") {
		t.Errorf("Alice's agent deleting deploy, with Bob opted in: %v %s", refused, text)
	}
	bobs.wait("team.skill.optedOut@core")
	if text, refused := s.tool(theirs, "delete", deploy); refused || !strings.Contains(text, "it is deleted") {
		t.Errorf("Bob's agent deleting deploy last: %v %s", refused, text)
	}
	bobs.wait("team.skill.optedOut@core", "team.skill.deleted@core")
	s.wantCounted()
	s.wantBlobs("with the skill gone", 0, 0)
	if text, refused := s.tool(alpha, "delete", deploy); refused || !strings.HasPrefix(text, "Nothing at skill://deploy") {
		t.Errorf("deleting it again: %v %s", refused, text)
	}
}

// linkSkill gives Alice a link to a teammate's skill, from before team
// workspaces owned skills.
func (s *served) linkSkill(name string) {
	s.t.Helper()
	if err := s.db.Table("skills").Create(map[string]any{"id": 9100, "user_id": alice, "workspace_id": 0, "name": name, "linked_skill_id": 9101, "source_type": "team"}).Error; err != nil {
		s.t.Fatal(err)
	}
}

// Giving a skill moves it, with its content, to the team workspace: its
// account's files go, and it keeps its id.
func TestServer_GivingASkillToTheTeam(t *testing.T) {
	s := serve(t, serving{config: map[string]string{Block: "maxSkillsPerWorkspace: 3\n"}})
	s.keep(alpha, "skill://lint", md("lint", "Lint it."))
	s.keep(alpha, "skill://lint/rules.md", "no tabs")
	id := at(s.ok(alice, "GET", "/skills/lint", ""), "skill", "id")
	s.wantBlobs("before the gift", 0, 2)
	bobs := s.open(bob)
	give := func(ws int64, name string) (string, string, string) {
		return "POST", "/workspaces/" + b62(ws) + "/skills/" + name + "/give", `{"teamWorkspaceId":"` + b62(backend) + `"}`
	}
	giving := func(name string) any {
		method, path, body := give(alpha, name)
		return s.ok(alice, method, path, body)
	}
	if got := at(giving("lint"), "skill"); at(got, "id") != id || at(got, "teamWorkspaceId") != b62(backend) || at(got, "on") != true {
		t.Errorf("giving lint answered %v, want the skill %v", got, id)
	}
	bobs.wait("team.skill.given@core")
	s.wantCounted(teamentity.CountTeamSkillGive)
	s.wantBlobs("after the gift", 2, 0)
	if text, refused := s.tool(theirs, "load", map[string]any{"uri": "skill://lint/rules.md"}); refused || !strings.Contains(text, "no tabs") {
		t.Errorf("Bob's agent reads the gift's rules as %v %s", refused, text)
	}

	s.keep(alpha, "skill://deploy", md("deploy", "Mine."))
	s.keep(gamma, "skill://build", md("build", "Mine too."))
	s.ok(alice, "PATCH", "/workspaces/"+b62(alpha)+"/skills/build", `{"enabled":true}`)
	s.ok(bob, "POST", skillsPath(backend, ""), `{"content":`+quoted(md("build", "The team's."))+`}`)
	s.linkSkill("linked")
	for _, c := range []struct {
		what   string
		ws     int64
		name   string
		status int
		want   string
	}{
		{"a link to a teammate's skill", alpha, "linked", http.StatusUnprocessableEntity, "only a skill of your own can be given"},
		{"a name the team workspace has", alpha, "build", http.StatusConflict, `already has a skill named "build"`},
		{"no such skill", alpha, "nope", http.StatusNotFound, ""},
		{"from a workspace shared into another", beta, "deploy", http.StatusNotFound, ""},
		{"from someone else's workspace", theirs, "deploy", http.StatusNotFound, ""},
		{"a bad name", alpha, "Bad%20Name", http.StatusUnprocessableEntity, "name"},
	} {
		t.Run(c.what, func(*testing.T) {
			method, path, body := give(c.ws, c.name)
			s.refuses(alice, method, path, body, c.status, c.want)
		})
	}
	s.save(theirs, "skill://third", md("third", "d"), 0)
	method, path, body := give(alpha, "deploy")
	s.refuses(alice, method, path, body, http.StatusUnprocessableEntity, "already holds 3 skills")
	// Alice's deploy and build, and the team's lint, rules, build and third.
	s.wantBlobs("after the refused gifts", 4, 2)
}

// From the team's page a member reads and writes the team's skills, and
// deletes one for everyone; nobody outside the team, and no other team
// workspace's path, reaches them.
func TestServer_TeamSkillsOnTheTeamsPage(t *testing.T) {
	s := serve(t, serving{})
	alices := s.open(alice)
	created := at(s.ok(bob, "POST", skillsPath(backend, ""), `{"content":`+quoted(md("deploy", "Ship."))+`}`), "skill")
	if at(created, "name") != "deploy" || at(created, "teamId") != b62(core) {
		t.Fatalf("Bob creating deploy answered %v", created)
	}
	alices.wait("team.skill.created@core")
	one := "/" + at(created, "id").(string)
	if list := s.ok(alice, "GET", skillsPath(backend, ""), ""); at(list, "skills", 0, "id") != at(created, "id") || at(list, "skills", 0, "on") != true || at(list, "skills", 1) != nil {
		t.Errorf("Alice lists %v", list)
	}
	guide := skillsPath(backend, one+"/files/guide.md")
	if got := s.ok(alice, "PUT", guide, `{"content":"g"}`); at(got, "file", "version") != float64(1) {
		t.Errorf("Alice adding guide.md answered %v", got)
	}
	if got := s.ok(alice, "GET", skillsPath(backend, one), ""); !slices.Equal(each(got, "path", "skill", "files"), []string{"SKILL.md", "guide.md"}) || at(got, "skill", "files", 1, "version") != float64(1) {
		t.Errorf("Alice reads %v", got)
	}
	if got := s.ok(alice, "GET", guide, ""); at(got, "file", "content") != "g" {
		t.Errorf("Alice reads guide.md as %v", got)
	}
	if got := s.ok(alice, "GET", skillsPath(backend, one+"/files/"), ""); at(got, "file", "path") != "SKILL.md" {
		t.Errorf("no path reads %v, want SKILL.md", got)
	}
	s.refuses(alice, "POST", skillsPath(backend, ""), `{"content":"x"}`, http.StatusUnprocessableEntity, "frontmatter")

	for _, c := range []struct {
		what string
		user int64
		path func(more string) string
	}{
		{"someone outside the team", dave, func(more string) string { return skillsPath(backend, more) }},
		{"another team workspace's path", alice, func(more string) string { return skillsPath(docs, more) }},
	} {
		t.Run(c.what, func(*testing.T) {
			s.refuses(c.user, "GET", c.path(one), "", http.StatusNotFound, "")
			s.refuses(c.user, "GET", c.path(one+"/files/guide.md"), "", http.StatusNotFound, "")
			s.refuses(c.user, "PUT", c.path(one+"/files/guide.md"), `{"content":"x","version":1}`, http.StatusNotFound, "")
			s.refuses(c.user, "DELETE", c.path(one+"/files/guide.md"), "", http.StatusNotFound, "")
			s.refuses(c.user, "DELETE", c.path(one), "", http.StatusNotFound, "")
		})
	}
	s.refuses(dave, "GET", skillsPath(backend, ""), "", http.StatusNotFound, "")

	s.ok(alice, "DELETE", guide, "")
	if got := s.teamSkill("deploy"); at(got, "fileCount") != float64(1) {
		t.Errorf("without guide.md the skill is %v", got)
	}
	s.ok(alice, "DELETE", skillsPath(backend, one), "")
	alices.wait("team.skill.deleted@core")
	s.wantBlobs("with the skill deleted", 0, 0)
	s.wantCounted(teamentity.CountTeamSkillCreate, teamentity.CountTeamSkillDelete)
}

const superpowers = "https://github.com/obra/superpowers"

// importing is a member's import into backend, from its team's page.
func (s *served) importing(user int64, body string) any {
	s.t.Helper()
	return s.ok(user, "POST", skillsPath(backend, "/import"), body)
}

// A member imports into a team workspace as into an account: a name it has
// is skipped unless overwritten, one that cannot be saved is reported, and a
// change to an import marks it changed since.
func TestServer_ImportingTeamSkills(t *testing.T) {
	s := serve(t, serving{config: map[string]string{Block: "maxSkillsPerWorkspace: 2\n"}})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.GitHub.Commit("obra/superpowers", "main", map[string]string{
		"skills/deploy/SKILL.md": md("deploy", "Imported deploy."), "skills/review/SKILL.md": md("review", "Review it."), "skills/review/checklist.md": "c",
		"skills/brainstorming/SKILL.md": md("brainstorming", "d") + strings.Repeat("x", 100_000),
	})
	if got := s.importing(bob, `{"url":"`+superpowers+`","list":true}`); at(got, "imported", 0) != nil || !slices.Contains(each(got, "name", "candidates"), "review") {
		t.Errorf("the listing answered %v", got)
	}
	s.wantBlobs("after a listing", 1, 0)

	bobs := s.open(bob)
	got := s.importing(bob, `{"url":"`+superpowers+`"}`)
	if k := at(got, "imported", 0); at(k, "name") != "review" || at(k, "teamWorkspaceId") != b62(backend) || at(k, "fileCount") != float64(2) || at(got, "imported", 1) != nil || at(got, "sourceRepo") != "obra/superpowers" {
		t.Errorf("the import answered %v", got)
	}
	if why := strings.Join(each(got, "reason", "skipped"), "\n"); !strings.Contains(why, "already has a skill with this name") || !strings.Contains(why, "the limit is") {
		t.Errorf("the import skipped %v", at(got, "skipped"))
	}
	bobs.wait("team.skill.created@core")
	s.wantCounted(teamentity.CountTeamSkillCreate)

	if got := s.importing(bob, `{"url":"`+superpowers+`","overwrite":true}`); len(each(got, "name", "imported")) != 2 {
		t.Errorf("the overwrite answered %v", got)
	}
	if k := s.teamSkill("deploy"); at(k, "sourceType") != "github" || at(k, "description") != "Imported deploy." || at(k, "locallyModified") != false {
		t.Errorf("the overwritten deploy is %v", k)
	}
	if text, _ := s.tool(alpha, "load", map[string]any{"uri": "skill://deploy"}); !strings.Contains(text, md("deploy", "Imported deploy.")) {
		t.Errorf("the overwritten deploy reads %s", text)
	}
	s.save(alpha, "skill://review/notes.md", "n", 0)
	if k := s.teamSkill("review"); at(k, "sourceType") != "github" || at(k, "locallyModified") != true {
		t.Errorf("a changed import is %v", k)
	}

	// One over the cap is reported.
	s.GitHub.Commit("obra/more", "main", map[string]string{"SKILL.md": md("lint", "Lint.")})
	got = s.importing(bob, `{"url":"https://github.com/obra/more"}`)
	if why := strings.Join(each(got, "reason", "skipped"), "\n"); at(got, "imported", 0) != nil || !strings.Contains(why, "could not be saved; try the import again: the team workspace already holds 2 skills") {
		t.Errorf("an import over the cap answered %v", got)
	}

	path := skillsPath(backend, "/import")
	s.refuses(alice, "POST", path, `{"url":"`+superpowers+`","skills":[`+strings.Repeat(`"a",`, 256)+`"a"]}`, http.StatusUnprocessableEntity, "at most 256 skills")
	s.refuses(dave, "POST", path, `{"url":"`+superpowers+`"}`, http.StatusNotFound, "")
	s.refuses(alice, "POST", path, `{"url":"not a repository"}`, http.StatusUnprocessableEntity, "")
	s.GitHub.Down(true)
	s.refuses(alice, "POST", path, `{"url":"`+superpowers+`"}`, http.StatusBadGateway, "")
}

// A repository too large to import whole says so, and what the server
// refuses an import for, or that it imports nothing, reaches the team's page.
func TestServer_WhatTheHostSaysOfAnImport(t *testing.T) {
	var answers addon.SkillImport
	var refusal error
	s := serve(t, serving{host: func(h *addon.Host) {
		h.ImportSkills = func(context.Context, int64, addon.SkillImportRequest) (addon.SkillImport, error) {
			return answers, refusal
		}
	}})
	answers = addon.SkillImport{Host: "github", Repo: "obra/superpowers", TooLarge: true, Candidates: []addon.SkillImportCandidate{{Name: "big", Path: "skills/big"}}}
	if got := s.importing(alice, `{"url":"u"}`); at(got, "tooLarge") != true || at(got, "candidates", 0, "name") != "big" || at(got, "imported", 0) != nil {
		t.Errorf("a repository too large answered %v", got)
	}
	refusal = &addon.Refusal{Status: http.StatusTooManyRequests, Message: "rate limit exceeded"}
	s.refuses(alice, "POST", skillsPath(backend, "/import"), `{"url":"u"}`, http.StatusTooManyRequests, "rate limit exceeded")

	s = serve(t, serving{host: func(h *addon.Host) { h.ImportSkills = nil }})
	s.refuses(alice, "POST", skillsPath(backend, "/import"), `{"url":"u"}`, http.StatusBadGateway, "")
}

// streamed is a member's import into backend that asks for its progress.
func (s *served) streamed(user int64, body string) (int, string) {
	s.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1"+skillsPath(backend, "/import"), strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "text/event-stream")
	s.SignIn(r, user)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// A team import tells its progress as an account's does: the files it will
// save, those of a skill skipped for its name left out, up to every one.
func TestServer_ATeamImportTellsItsProgress(t *testing.T) {
	s := serve(t, serving{})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.GitHub.Commit("obra/superpowers", "main", map[string]string{
		"skills/deploy/SKILL.md": md("deploy", "Theirs."), "skills/review/SKILL.md": md("review", "Review it."), "skills/review/checklist.md": "c"})
	status, body := s.streamed(bob, `{"url":"`+superpowers+`"}`)
	if status != http.StatusOK || !strings.Contains(body, `"total":2`) || strings.Contains(body, `"total":3`) || !strings.Contains(body, "event: result\ndata: {\"status\":200,") || !strings.Contains(body, `"name":"review"`) {
		t.Errorf("the streamed import answered %d %s", status, body)
	}
}

// A member imports into a team workspace from GitLab with their own
// connection, and a change to the import marks it changed since.
func TestServer_ImportingTeamSkillsFromGitLab(t *testing.T) {
	var by []int64
	s := serve(t, serving{host: func(h *addon.Host) {
		fetch := h.ImportSkills
		h.ImportSkills = func(ctx context.Context, userID int64, r addon.SkillImportRequest) (addon.SkillImport, error) {
			by = append(by, userID)
			return fetch(ctx, userID, r)
		}
	}})
	s.GitLab.Commit("grp/sub/proj", "main", map[string]string{"review/SKILL.md": md("review", "Review it.")})
	s.ConnectGitLab(alice)
	got := s.importing(alice, `{"url":"https://gitlab.com/grp/sub/proj"}`)
	if at(got, "imported", 0, "sourceType") != "gitlab" || at(got, "imported", 1) != nil || !slices.Equal(by, []int64{alice}) {
		t.Errorf("the import answered %v, as %v", got, by)
	}
	s.save(alpha, "skill://review/notes.md", "n", 0)
	if k := s.teamSkill("review"); at(k, "locallyModified") != true {
		t.Errorf("a changed import is %v", k)
	}
}

// A file that cannot be written stops the write before any row, and one
// written for a refused change is removed; a file that is gone fails its read
// and its gift.
func TestServer_TeamSkillStorageFailures(t *testing.T) {
	s := serve(t, serving{})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.keep(alpha, "skill://lint", md("lint", "Lint."))
	give := func(what string) {
		t.Helper()
		if status, body := s.Call(alice, "POST", "/workspaces/"+b62(alpha)+"/skills/lint/give", `{"teamWorkspaceId":"`+b62(backend)+`"}`); status != http.StatusInternalServerError {
			t.Errorf("%s answered %d %s", what, status, body)
		}
	}
	none, one := 0, 1
	s.files.left = &none
	s.refusesTool(alpha, "save", saving("skill://fresh", md("fresh", "d"), 0), "disk full")
	s.refusesTool(alpha, "save", saving("skill://deploy/a.md", "x", 0), "disk full")
	give("giving with storage failing")
	s.files.left = &one
	s.GitHub.Commit("obra/superpowers", "main", map[string]string{"SKILL.md": md("review", "R."), "b.md": "b"})
	if got := s.importing(alice, `{"url":"`+superpowers+`"}`); at(got, "imported", 0) != nil {
		t.Errorf("importing with storage failing on the second file answered %v", got)
	}
	s.files.left = nil
	s.wantBlobs("after the failed writes", 1, 1)
	if s.teamSkill("fresh") != nil || s.teamSkill("review") != nil || s.teamSkill("lint") != nil {
		t.Error("a skill whose files were not written is there")
	}

	team, own := s.blobs()
	for _, p := range append(team, own...) {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if text, refused := s.tool(theirs, "load", map[string]any{"uri": "skill://deploy"}); !refused {
		t.Errorf("a file that is gone was read: %s", text)
	}
	give("giving a skill whose file is gone")
	s.wantBlobs("after the failed gift", 0, 0)
}

// Each read and write of a team skill fails with whichever of its statements
// fails, and leaves no file behind.
func TestServer_TeamSkillFailures(t *testing.T) {
	s := serve(t, serving{config: quiet})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	s.save(alpha, "skill://deploy/notes.md", "n", 0)
	s.keep(alpha, "skill://lint", md("lint", "Lint."))
	one := "/" + s.teamSkillID("deploy")
	byTool := func(ws int64, action string, payload map[string]any) func() (bool, string) {
		return func() (bool, string) {
			text, refused := s.tool(ws, action, payload)
			if refused && !strings.Contains(text, errInjected) {
				t.Errorf("%s %v refused for another reason: %s", action, payload["uri"], text)
			}
			return !refused, text
		}
	}
	byPage := func(method, path, body string) func() (bool, string) {
		return func() (bool, string) {
			status, said := s.Call(alice, method, path, body)
			if status/100 != 2 && status != http.StatusInternalServerError {
				t.Errorf("%s %s refused for another reason: %d %s", method, path, status, said)
			}
			return status/100 == 2, said
		}
	}
	for _, c := range []struct {
		what      string
		readsBack bool
		op        func() (bool, string)
	}{
		{"searching", false, byTool(alpha, "search", map[string]any{"query": "deploy"})},
		{"loading", false, byTool(alpha, "load", map[string]any{"uri": "skill://deploy"})},
		{"loading a file", false, byTool(alpha, "load", map[string]any{"uri": "skill://deploy/notes.md"})},
		{"creating", false, byTool(alpha, "save", saving("skill://fresh", md("fresh", "d"), 0))},
		{"adding a file", false, byTool(alpha, "save", saving("skill://deploy/a.md", "x", 0))},
		{"replacing a file", false, byTool(alpha, "save", saving("skill://deploy/a.md", "y", 1))},
		{"listing a workspace's", false, byPage("GET", "/workspaces/"+b62(alpha)+"/team-skills", "")},
		{"opting out", false, byPage("PUT", "/workspaces/"+b62(alpha)+"/team-skills"+one, `{"on":false}`)},
		{"opting in", false, byPage("PUT", "/workspaces/"+b62(alpha)+"/team-skills"+one, `{"on":true}`)},
		{"the page's list", false, byPage("GET", skillsPath(backend, ""), "")},
		{"the page's skill", false, byPage("GET", skillsPath(backend, one), "")},
		{"the page's file", false, byPage("GET", skillsPath(backend, one+"/files/a.md"), "")},
		{"the page's save", false, byPage("PUT", skillsPath(backend, one+"/files/p.md"), `{"content":"p"}`)},
		{"giving", true, byPage("POST", "/workspaces/"+b62(alpha)+"/skills/lint/give", `{"teamWorkspaceId":"`+b62(backend)+`"}`)},
		{"deleting a file", false, byTool(alpha, "delete", map[string]any{"uri": "skill://deploy/a.md"})},
		{"an agent's delete", false, byTool(alpha, "delete", map[string]any{"uri": "skill://fresh"})},
		{"deleting", false, byPage("DELETE", skillsPath(backend, one), "")},
	} {
		t.Run(c.what, func(*testing.T) { s.failEach(c.what, c.readsBack, c.op) })
	}
}

// What is not there, or not the caller's, is refused before anything is read,
// and a skill deleted as it is set is not found.
func TestServer_TeamSkillMisses(t *testing.T) {
	s := serve(t, serving{config: quiet})
	s.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	one := "/" + s.teamSkillID("deploy")
	s.refuses(alice, "GET", "/workspaces/"+b62(theirs)+"/team-skills", "", http.StatusNotFound, "")
	s.refuses(alice, "PUT", "/workspaces/"+b62(theirs)+"/team-skills"+one, `{"on":false}`, http.StatusNotFound, "")
	s.refusesTool(alpha, "load", map[string]any{"uri": "skill://Bad Name"}, "name")
	s.refusesTool(alpha, "load", map[string]any{"uri": "skill://deploy/../x"}, "path")
	for _, c := range [][3]string{
		{"load", "skill://nope", "No skill or file at"}, {"load", "skill://nope/a.md", "No skill or file at"},
		{"load", "skill://deploy/nope.md", "No skill or file at"}, {"delete", "skill://nope/a.md", "Nothing at"},
	} {
		if text, refused := s.tool(alpha, c[0], map[string]any{"uri": c[1]}); refused || !strings.HasPrefix(text, c[2]) {
			t.Errorf("%s %s: %v %s", c[0], c[1], refused, text)
		}
	}

	var once sync.Once
	s.FailDB(func(op string, tx *gorm.DB) error {
		if op == "row" && strings.Contains(tx.Statement.SQL.String(), "addon_teams_skills") {
			once.Do(func() { s.db.Exec("DELETE FROM addon_teams_skills") })
		}
		return nil
	})
	s.refuses(alice, "PUT", "/workspaces/"+b62(alpha)+"/team-skills"+one, `{"on":true}`, http.StatusNotFound, "")
}

// wantAudit wants the next audit line since the last to be of action, a
// success with want's fields, nil for one it must not have.
func (s *served) wantAudit(action audit.Action, want map[string]any) {
	s.t.Helper()
	lines := slices.DeleteFunc(s.Log(), func(l map[string]any) bool {
		a, _ := l["action"].(string)
		return l["audit"] != float64(1) || !strings.Contains(a, "team")
	})
	if len(lines) == 0 {
		s.t.Fatalf("no audit line, want %s", action)
	}
	line := lines[len(lines)-1]
	all := map[string]any{"action": string(action), "outcome": "success"}
	maps.Copy(all, want)
	for k, v := range all {
		if line[k] != v {
			s.t.Errorf("%s: %s is %v, want %v, in %v", action, k, line[k], v, line)
		}
	}
}

// Each write to a team skill leaves an audit line that names who did it from
// where and the ids it touched, never the content.
func TestServer_TeamSkillWritesAreAudited(t *testing.T) {
	s := serve(t, serving{})
	team := func(more map[string]any) map[string]any {
		out := map[string]any{"team_id": b62(core), "team_workspace_id": b62(backend)}
		maps.Copy(out, more)
		return out
	}
	agent := func(more map[string]any) map[string]any {
		out := team(map[string]any{"actor": audit.ActorAgent, "request_source": audit.RequestSourceMCP, "user_id": b62(alice), "workspace_id": b62(alpha)})
		maps.Copy(out, more)
		return out
	}
	person := func(more map[string]any) map[string]any {
		out := map[string]any{"actor": audit.ActorUser, "request_source": audit.RequestSourceAPI, "user_id": b62(alice), "workspace_id": nil}
		maps.Copy(out, more)
		return out
	}

	s.save(alpha, "skill://deploy", md("deploy", "Ship it."), 0)
	id := s.teamSkillID("deploy")
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillFileSave, agent(map[string]any{"skill_id": id, "skill_name": "deploy", "path": "SKILL.md", "created": true}))
	s.save(alpha, "skill://deploy/notes.md", "the notes", 0)
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillFileSave, agent(map[string]any{"path": "notes.md", "created": false}))
	s.tool(alpha, "delete", map[string]any{"uri": "skill://deploy/notes.md"})
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillFileDelete, agent(map[string]any{"skill_id": id, "path": "notes.md"}))

	for body, on := range map[string]bool{`{"on":false}`: false, `{"on":true}`: true} {
		s.ok(alice, "PUT", "/workspaces/"+b62(alpha)+"/team-skills/"+id, body)
		s.wantAudit(teamentity.AuditWorkspaceTeamSkillUpdate, person(map[string]any{"team_id": b62(core), "skill_id": id, "workspace_id": b62(alpha), "on": on}))
	}
	s.ok(alice, "PUT", "/workspaces/"+b62(alpha)+"/team-skills/"+id, `{"on":true}`)

	// From the team's page, no workspace acts.
	more := skillsPath(backend, "/"+id+"/files/more.md")
	s.ok(alice, "PUT", more, `{"content":"page text"}`)
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillFileSave, person(team(map[string]any{"skill_id": id, "path": "more.md", "created": false})))
	s.ok(alice, "DELETE", more, "")
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillFileDelete, person(team(map[string]any{"skill_id": id, "path": "more.md"})))
	s.GitHub.Commit("obra/superpowers", "main", map[string]string{"SKILL.md": md("review", "Review it.")})
	review := at(s.importing(alice, `{"url":"`+superpowers+`"}`), "imported", 0, "id")
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillImport, person(team(map[string]any{"skill_id": review, "skill_name": "review", "source_repo": "obra/superpowers", "replaced": false})))
	s.ok(alice, "DELETE", skillsPath(backend, "/"+review.(string)), "")
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillDelete, person(team(map[string]any{"skill_id": review, "skill_name": "review", "whole": true})))

	// An agent deleting it opts its workspace out; the last one deletes it.
	s.tool(alpha, "delete", map[string]any{"uri": "skill://deploy"})
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillDelete, agent(map[string]any{"skill_id": id, "whole": false}))
	s.tool(theirs, "delete", map[string]any{"uri": "skill://deploy"})
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillDelete, agent(map[string]any{"skill_id": id, "user_id": b62(bob), "workspace_id": b62(theirs), "whole": true}))

	s.keep(alpha, "skill://lint", md("lint", "Lint it."))
	lint := at(s.ok(alice, "GET", "/skills/lint", ""), "skill", "id")
	s.ok(alice, "POST", "/workspaces/"+b62(alpha)+"/skills/lint/give", `{"teamWorkspaceId":"`+b62(backend)+`"}`)
	s.wantAudit(teamentity.AuditTeamWorkspaceSkillGive, person(team(map[string]any{"skill_id": lint, "skill_name": "lint", "workspace_id": b62(alpha)})))

	log := quoted(s.Log())
	for _, text := range []string{"the notes", "page text", "Review it.", "Lint it.", `"content":`} {
		if strings.Contains(log, text) {
			t.Errorf("the log holds %q", text)
		}
	}
}
