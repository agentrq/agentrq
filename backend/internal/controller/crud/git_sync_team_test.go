// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/mustafaturan/monoflake"
)

func teamSyncReq(user, version int64) entity.TeamGitSyncRequest {
	return entity.TeamGitSyncRequest{UserID: user, TeamID: tkTeam, TeamWorkspaceID: tkBackend, Version: version}
}

func teamSyncSave(user, version int64, repo string) entity.SaveTeamGitSyncRequest {
	return entity.SaveTeamGitSyncRequest{TeamGitSyncRequest: teamSyncReq(user, version), Provider: "github", Repo: repo}
}

// A member sets a team workspace's sync from the team's version, and its
// skills are pushed with that member's connection, after their change or a
// teammate's; it stops pushing once they leave the team.
func TestGitSync_TeamWorkspace(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.mustCreate(t, "team-only")

	if rs, err := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0)); err != nil || rs.Enabled {
		t.Fatalf("none yet: %+v, %v", rs, err)
	}
	if _, err := e.tg.GetTeamGitSync(e.ctx, entity.TeamGitSyncRequest{UserID: skUser, TeamID: tkOtherTeam, TeamWorkspaceID: tkInfra}); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("another team's: %v", err)
	}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, entity.SaveTeamGitSyncRequest{TeamGitSyncRequest: teamSyncReq(skUser, 1), Provider: "svn", Repo: "a/b"}); !isSkillRefusal(err) {
		t.Fatalf("an unknown host: %v", err)
	}
	var ve *entity.TeamVersionError
	if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 7, "acme/skills")); !errors.As(err, &ve) || ve.Version != 1 {
		t.Fatalf("from a replaced version: %v", err)
	}

	rs, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, " acme/skills.git "))
	if err != nil || !rs.Enabled || rs.Version != 2 || rs.Repo != "acme/skills" || rs.Branch != DefaultGitSyncBranch {
		t.Fatalf("saving: %+v, %v", rs, err)
	}
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 1 {
		t.Fatalf("push: %v, %d pushes", err, e.pusher.count())
	}
	if got := e.pusher.pushes[0]; got.Repo != "acme/skills" || got.Token != "wtok-9-skills" {
		t.Fatalf("pushed to %+v", got)
	}
	team := ".agentrq/skills/" + monoflake.ID(tkBackend).String()
	files := e.pusher.files
	if len(files) != 1 || files[team+"/team-only/SKILL.md"] == nil {
		t.Fatalf("files %v", keys(files))
	}
	if snap := e.pusher.snap; snap.ID != monoflake.ID(tkBackend).String() || len(snap.Skills) != 1 || len(snap.Memory) != 0 {
		t.Fatalf("snapshot %+v", snap)
	}
	if n := len(e.events.actions); n < 2 || e.events.actions[n-2] != entity.ActionTeamGitSyncSave || e.events.actions[n-1] != entity.ActionTeamGitSyncPush {
		t.Fatalf("events %v", e.events.actions)
	}
	if rs, _ := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0)); rs.LastCommit != "c1" || rs.LastError != "" {
		t.Fatalf("a teammate reads %+v", rs)
	}

	// Nothing changed: no push. A new skill, queued by a teammate: pushed.
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 1 {
		t.Fatalf("unchanged: %v, %d pushes", err, e.pusher.count())
	}
	e.mustCreate(t, "second")
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 || e.pusher.files[team+"/second/SKILL.md"] == nil {
		t.Fatalf("a teammate's queue: %v, %d pushes", err, e.pusher.count())
	}

	// The member who set it leaves: it pushes nothing, and says why.
	if err := e.db.Where("user_id = ? AND team_id = ?", skUser, tkTeam).Delete(&model.TeamMember{}).Error; err != nil {
		t.Fatal(err)
	}
	e.mustCreateAs(t, "third")
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 {
		t.Fatalf("after leaving: %v, %d pushes", err, e.pusher.count())
	}
	rs, _ = e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0))
	if !strings.Contains(rs.LastError, "no longer in the team") {
		t.Fatalf("after leaving the sync reads %+v", rs)
	}
	if got := e.events.pushOutcomes(); !slices.Equal(got, []string{entity.GitSyncPushSuccess, entity.GitSyncPushSuccess, entity.GitSyncPushFailed}) || e.events.actions[len(e.events.actions)-1] != entity.ActionTeamGitSyncPush {
		t.Fatalf("push outcomes %v, events %v", got, e.events.actions)
	}

	// A teammate saves it again, and stops it.
	if rs, err = e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skOther, 2, "acme/skills")); err != nil || rs.Version != 3 {
		t.Fatalf("saving again: %+v, %v", rs, err)
	}
	if _, err := e.tg.DeleteTeamGitSync(e.ctx, teamSyncReq(skOther, 2)); !errors.As(err, &ve) || ve.Version != 3 {
		t.Fatalf("stopping from a replaced version: %v", err)
	}
	if v, err := e.tg.DeleteTeamGitSync(e.ctx, teamSyncReq(skOther, 3)); err != nil || v != 4 {
		t.Fatalf("stopping: %d, %v", v, err)
	}
	if _, err := e.tg.DeleteTeamGitSync(e.ctx, teamSyncReq(skOther, 4)); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("stopping again: %v", err)
	}
}

// mustCreateAs creates a team skill from the teammate's workspace.
func (e *gitSyncEnv) mustCreateAs(t *testing.T, name string) {
	t.Helper()
	if _, err := e.agentSave(skForgn, monoflake.ID(skOther).String(), name, "", md(name, "About "+name+"."), nil); err != nil {
		t.Fatalf("creating %s: %v", name, err)
	}
}

// Two team workspaces of one team, each with a skill of one name, syncing to
// one branch: each pushes its own folder, so neither overwrites the other's.
func TestGitSync_TeamWorkspacesShareABranch(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	for _, s := range []struct {
		ws, tw int64
		about  string
	}{{skWS, tkBackend, "Deploys the backend."}, {skWS2, tkDocs, "Deploys the docs."}} {
		if _, err := e.ts.SaveWorkspaceTeamSkillFile(entity.WithOrigin(e.ctx, entity.OriginMCP), entity.SaveWorkspaceTeamSkillFileRequest{
			WorkspaceID: s.ws, UserID: skUserStr, Name: "deploy", Content: md("deploy", s.about), TeamWorkspaceID: s.tw}); err != nil {
			t.Fatalf("creating deploy in %d: %v", s.tw, err)
		}
	}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, "acme/skills")); err != nil {
		t.Fatal(err)
	}
	docs := entity.SaveTeamGitSyncRequest{TeamGitSyncRequest: entity.TeamGitSyncRequest{UserID: skUser, TeamID: tkTeam, TeamWorkspaceID: tkDocs, Version: 2}, Provider: "github", Repo: "acme/skills"}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, docs); err != nil {
		t.Fatal(err)
	}
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 2 {
		t.Fatalf("push: %v, %d pushes", err, e.pusher.count())
	}
	pushed := map[string][]byte{}
	for _, snap := range e.pusher.snaps {
		for p, c := range snap.Files {
			if prev, ok := pushed[p]; ok && string(prev) != string(c) {
				t.Fatalf("two syncs pushed different %s", p)
			}
			pushed[p] = c
		}
	}
	backend := ".agentrq/skills/" + monoflake.ID(tkBackend).String() + "/deploy/SKILL.md"
	docsDir := ".agentrq/skills/" + monoflake.ID(tkDocs).String() + "/deploy/SKILL.md"
	if !strings.Contains(string(pushed[backend]), "Deploys the backend.") || !strings.Contains(string(pushed[docsDir]), "Deploys the docs.") || len(pushed) != 2 {
		t.Fatalf("pushed %v", keys(pushed))
	}
}

func TestGitSync_TeamWorkspaceFailures(t *testing.T) {
	setup := func(t *testing.T) *gitSyncEnv {
		e := newGitSyncEnv(t)
		e.install(t, "acme", 9)
		e.mustCreate(t, "team-only")
		if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, "acme/skills")); err != nil {
			t.Fatal(err)
		}
		return e
	}
	t.Run("the team's skills unread", func(t *testing.T) {
		e := setup(t)
		if err := e.db.Migrator().DropTable(&model.TeamSkill{}); err != nil {
			t.Fatal(err)
		}
		if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
			t.Fatal(err)
		}
		if rs, _ := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skUser, 0)); rs.LastError == "" || strings.Contains(rs.LastError, "no longer") {
			t.Fatalf("the sync reads %+v", rs)
		}
	})
	t.Run("reads and writes of the sync", func(t *testing.T) {
		e := setup(t)
		failTeamSQL(e.db, "query", "FROM `addon_teams_workspace_git_syncs`", 0)
		if _, err := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skUser, 0)); err == nil {
			t.Error("get")
		}
		if err := e.c.handleGitSync(e.ctx, skUser); err == nil {
			t.Error("a queued sync")
		}
		if err := e.db.Migrator().DropTable(&model.TeamWorkspaceGitSync{}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 2, "o/r")); err == nil {
			t.Error("save")
		}
		// A push whose result cannot be stored still answers.
		job := e.c.pushGitJob(e.ctx, addOnGitJob(e.c.gitSyncAddOns[0], addon.GitTarget{ID: 1, Group: tkTeam, Scope: tkBackend, UserID: skUser, Provider: "github", Repo: "acme/skills", Branch: "agentrq", Message: "m", ClaimID: "x"}))
		if job.LastCommit != "c1" || job.target.Scope != tkBackend || job.target.LastCommit != "c1" {
			t.Errorf("the push answered %+v", job)
		}
	})
}
