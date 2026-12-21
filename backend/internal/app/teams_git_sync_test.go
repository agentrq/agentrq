// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
)

// The Teams add-on's part in the server's Git Sync, as the server wires it
// with Teams on. Each push waits as a queued one does, so the tests that
// push run in parallel.

func teamSyncReq(user, version int64) teamentity.TeamGitSyncRequest {
	return teamentity.TeamGitSyncRequest{UserID: user, TeamID: tkTeam, TeamWorkspaceID: tkBackend, Version: version}
}

func teamSyncSave(user, version int64, repo string) teamentity.SaveTeamGitSyncRequest {
	return teamentity.SaveTeamGitSyncRequest{TeamGitSyncRequest: teamSyncReq(user, version), Provider: "github", Repo: repo}
}

// mustCreateAs creates a team skill from the teammate's workspace.
func (e *gitSyncEnv) mustCreateAs(t *testing.T, name string) {
	t.Helper()
	if _, err := e.agentSave(skForgn, skOtherStr, name, "", md(name, "About "+name+"."), nil); err != nil {
		t.Fatalf("creating %s: %v", name, err)
	}
}

// A workspace's push has the team skills it is opted into, under their
// team workspace's folder, listed as the Teams add-on's; a teammate's
// change pushes it too.
func TestGitSync_AWorkspacesPushHasItsTeamSkills(t *testing.T) {
	t.Parallel()
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys."))
	e.save(t, skWS2, "elsewhere", "SKILL.md", md("elsewhere", "Not on here."))
	only := e.mustCreate(t, "team-only").Skill.ID
	e.mustCreate(t, "deploy-team")

	if rs := e.saveGitHub(t); !rs.Enabled || rs.LastError != "" || rs.LastCommit != "c1" {
		t.Fatalf("after saving: %+v", rs)
	}
	mine, team := ".agentrq/skills/"+monoflake.ID(skUser).String(), ".agentrq/skills/"+monoflake.ID(tkBackend).String()
	files := e.pusher.files
	if files[mine+"/deploy/SKILL.md"] == nil || files[team+"/team-only/SKILL.md"] == nil || files[team+"/deploy-team/SKILL.md"] == nil || len(files) != 3 {
		t.Fatalf("files %v", keys(files))
	}
	snap := e.pusher.snap
	if !slices.Contains(snap.Skills, gitsync.Entry{ID: "team-only", Path: team + "/team-only", By: "addon_teams_teams"}) || len(snap.Skills) != 3 ||
		!slices.Equal(contributors(snap), []string{"addon_teams_teams"}) {
		t.Fatalf("the team skills and contributors: %+v, %v", snap.Skills, snap.Contributors)
	}
	if got := e.events.pushOutcomes(); !slices.Equal(got, []string{entity.GitSyncPushSuccess}) {
		t.Fatalf("push outcomes %v", got)
	}

	// A teammate's new team skill, their change queued, pushes the
	// workspace shared with their team.
	e.mustCreateAs(t, "theirs")
	if err := e.handle(t, skOther); err != nil || e.pusher.count() != 2 || e.pusher.files[team+"/theirs/SKILL.md"] == nil {
		t.Fatalf("a teammate's change: %v, %d pushes, files %v", err, e.pusher.count(), keys(e.pusher.files))
	}
	// Opted out of one, the workspace pushes without it.
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, teamentity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: only}); err != nil {
		t.Fatal(err)
	}
	if err := e.handle(t, skUser); err != nil || e.pusher.count() != 3 || e.pusher.files[team+"/team-only/SKILL.md"] != nil {
		t.Fatalf("opted out: %v, %d pushes, files %v", err, e.pusher.count(), keys(e.pusher.files))
	}
}

// A workspace shared with a team pushes a teammate's memory as the Teams
// add-on's, so the branch keeps it while Teams is off; its own memory and
// the owner's skills are the sync's own folders, and what a claim from
// before add-ons took part lists outside them is Teams'.
func TestGitSync_ATeammatesMemoryIsTeams(t *testing.T) {
	t.Parallel()
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	for _, m := range []model.Memory{
		{ID: 901, UserID: skUser, WorkspaceID: skWS, Name: "memory.md", Content: "mine"},
		{ID: 902, UserID: skOther, WorkspaceID: skForgn, Name: "memory.md", Content: "theirs"},
	} {
		if _, err := e.params.Repository.SaveMemory(e.ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	e.saveGitHub(t)
	at := func(user, ws int64) string {
		return ".agentrq/memories/" + monoflake.ID(user).String() + "/" + monoflake.ID(ws).String()
	}
	mine, theirs := at(skUser, skWS), at(skOther, skForgn)
	snap := e.pusher.snap
	if !slices.Equal(snap.Memory, []gitsync.Entry{
		{ID: strings.TrimPrefix(mine, ".agentrq/memories/") + "/memory.md", Path: mine + "/memory.md"},
		{ID: strings.TrimPrefix(theirs, ".agentrq/memories/") + "/memory.md", Path: theirs + "/memory.md", By: teamsGitName},
	}) {
		t.Fatalf("memory %+v", snap.Memory)
	}
	if !slices.Equal(snap.Own, []string{".agentrq/skills/" + monoflake.ID(skUser).String(), mine}) || snap.Legacy != "teams" {
		t.Fatalf("own %v, legacy %q", snap.Own, snap.Legacy)
	}
}

// A workspace whose team skills cannot be read pushes nothing, and its
// sync says why.
func TestGitSync_AWorkspacesTeamSkillsUnread(t *testing.T) {
	t.Parallel()
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys."))
	e.saveGitHub(t)
	failTeamSQL(e.db, "row", "opted_in", 0)
	e.save(t, skWS, "deploy", "notes.md", "changed")
	if err := e.handle(t, skUser); err != nil || e.pusher.count() != 1 {
		t.Fatalf("push: %v, %d pushes", err, e.pusher.count())
	}
	if rs, _ := e.c.GetGitSync(e.ctx, e.syncReq()); !strings.Contains(rs.LastError, "injected failure") {
		t.Fatalf("the sync reads %+v", rs)
	}
}

// A member sets a team workspace's sync from the team's version, and its
// skills are pushed with that member's connection, after their change or a
// teammate's; it stops pushing once they leave the team.
func TestGitSync_TeamWorkspace(t *testing.T) {
	t.Parallel()
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.mustCreate(t, "team-only")

	if rs, err := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0)); err != nil || rs.Enabled {
		t.Fatalf("none yet: %+v, %v", rs, err)
	}
	if _, err := e.tg.GetTeamGitSync(e.ctx, teamentity.TeamGitSyncRequest{UserID: skUser, TeamID: tkOtherTeam, TeamWorkspaceID: tkInfra}); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("another team's: %v", err)
	}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, teamentity.SaveTeamGitSyncRequest{TeamGitSyncRequest: teamSyncReq(skUser, 1), Provider: "svn", Repo: "a/b"}); !isSkillRefusal(err) {
		t.Fatalf("an unknown host: %v", err)
	}
	var ve *teamentity.TeamVersionError
	if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 7, "acme/skills")); !errors.As(err, &ve) || ve.Version != 1 {
		t.Fatalf("from a replaced version: %v", err)
	}

	rs, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, " acme/skills.git "))
	if err != nil || !rs.Enabled || rs.Version != 2 || rs.Repo != "acme/skills" || rs.Branch != crud.DefaultGitSyncBranch {
		t.Fatalf("saving: %+v, %v", rs, err)
	}
	if err := e.handle(t, skUser); err != nil || e.pusher.count() != 1 {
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
	if snap := e.pusher.snap; snap.ID != monoflake.ID(tkBackend).String() || len(snap.Skills) != 1 || len(snap.Memory) != 0 || !slices.Equal(snap.Contributors, []string{"addon_teams_teams"}) {
		t.Fatalf("snapshot %+v", snap)
	}
	if got := e.events.last(); !slices.Equal(got, []string{teamentity.CountTeamGitSyncSave, teamentity.CountTeamGitSyncPush}) {
		t.Fatalf("events %v", got)
	}
	if rs, _ := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0)); rs.LastCommit != "c1" || rs.LastError != "" {
		t.Fatalf("a teammate reads %+v", rs)
	}

	// Nothing changed: no push. A new skill, queued by a teammate: pushed.
	if err := e.handle(t, skOther); err != nil || e.pusher.count() != 1 {
		t.Fatalf("unchanged: %v, %d pushes", err, e.pusher.count())
	}
	e.mustCreate(t, "second")
	if err := e.handle(t, skOther); err != nil || e.pusher.count() != 2 || e.pusher.files[team+"/second/SKILL.md"] == nil {
		t.Fatalf("a teammate's queue: %v, %d pushes", err, e.pusher.count())
	}

	// The member who set it leaves: it pushes nothing, and says why.
	if err := e.db.Where("user_id = ? AND team_id = ?", skUser, tkTeam).Delete(&teammodel.TeamMember{}).Error; err != nil {
		t.Fatal(err)
	}
	e.mustCreateAs(t, "third")
	if err := e.handle(t, skOther); err != nil || e.pusher.count() != 2 {
		t.Fatalf("after leaving: %v, %d pushes", err, e.pusher.count())
	}
	rs, _ = e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skOther, 0))
	if !strings.Contains(rs.LastError, "no longer in the team") {
		t.Fatalf("after leaving the sync reads %+v", rs)
	}
	if got := e.events.pushOutcomes(); !slices.Equal(got, []string{addon.GitPushSuccess, addon.GitPushSuccess, addon.GitPushFailed}) || e.events.last()[1] != teamentity.CountTeamGitSyncPush {
		t.Fatalf("push outcomes %v, events %v", got, e.events.last())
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

// Two team workspaces of one team, each with a skill of one name, syncing to
// one branch: each pushes its own folder, so neither overwrites the other's.
func TestGitSync_TeamWorkspacesShareABranch(t *testing.T) {
	t.Parallel()
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	for _, s := range []struct {
		ws, tw int64
		about  string
	}{{skWS, tkBackend, "Deploys the backend."}, {skWS2, tkDocs, "Deploys the docs."}} {
		if _, err := e.ts.SaveWorkspaceTeamSkillFile(entity.WithOrigin(e.ctx, entity.OriginMCP), teamentity.SaveWorkspaceTeamSkillFileRequest{
			WorkspaceID: s.ws, UserID: skUserStr, Name: "deploy", Content: md("deploy", s.about), TeamWorkspaceID: s.tw}); err != nil {
			t.Fatalf("creating deploy in %d: %v", s.tw, err)
		}
	}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 1, "acme/skills")); err != nil {
		t.Fatal(err)
	}
	docs := teamentity.SaveTeamGitSyncRequest{TeamGitSyncRequest: teamentity.TeamGitSyncRequest{UserID: skUser, TeamID: tkTeam, TeamWorkspaceID: tkDocs, Version: 2}, Provider: "github", Repo: "acme/skills"}
	if _, err := e.tg.SaveTeamGitSync(e.ctx, docs); err != nil {
		t.Fatal(err)
	}
	if err := e.handle(t, skUser); err != nil || e.pusher.count() != 2 {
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
	t.Parallel()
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
		t.Parallel()
		e := setup(t)
		if err := e.db.Migrator().DropTable(&teammodel.TeamSkill{}); err != nil {
			t.Fatal(err)
		}
		if err := e.handle(t, skUser); err != nil {
			t.Fatal(err)
		}
		if rs, _ := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skUser, 0)); rs.LastError == "" || strings.Contains(rs.LastError, "no longer") {
			t.Fatalf("the sync reads %+v", rs)
		}
	})
	t.Run("reads and writes of the sync", func(t *testing.T) {
		t.Parallel()
		e := setup(t)
		failTeamSQL(e.db, "query", "FROM `addon_teams_workspace_git_syncs`", 0)
		if _, err := e.tg.GetTeamGitSync(e.ctx, teamSyncReq(skUser, 0)); err == nil {
			t.Error("get")
		}
		if err := e.handle(t, skUser); err == nil {
			t.Error("a queued sync")
		}
		if err := e.db.Migrator().DropTable(&teammodel.TeamWorkspaceGitSync{}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.tg.SaveTeamGitSync(e.ctx, teamSyncSave(skUser, 2, "o/r")); err == nil {
			t.Error("save")
		}
	})
}

// A team workspace's sync whose last push failed is pushed again as an
// account's own is: at the start, or in cluster mode once the account is
// routed to an instance; a failed read queues nothing, and says so.
func TestGitSync_ATeamWorkspacesFailedPushIsRetried(t *testing.T) {
	e := newTeamSkillEnv(t)
	if err := e.db.Create(&teammodel.TeamWorkspaceGitSync{ID: 78, TeamID: tkTeam, TeamWorkspaceID: tkBackend, UserID: skUser, Provider: "github", Repo: "o/t", Branch: "agentrq", LastError: "boom"}).Error; err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(e.ctx)
	t.Cleanup(stop)
	node := func(onJoin bool) (crud.Controller, *heldQueue) {
		q := &heldQueue{}
		teams := teamGitSync(e, nil)
		return crud.New(crud.Params{Repository: e.params.Repository, GitSync: &fakePusher{}, GitQueue: q, GitSyncRetryOnJoin: onJoin,
			GitSyncAddOns: []crud.GitSyncAddOn{{Name: "addon_teams_teams", GitSync: teams}}}), q
	}

	// Not in cluster mode, the start queues it.
	single, q := node(false)
	if err := single.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(q.waiting, []int64{skUser}) {
		t.Fatalf("queued at start: %v", q.waiting)
	}

	// In cluster mode, the start does not; the join of its account does,
	// once, and the join of an account with none queues nothing.
	node2, q2 := node(true)
	if err := node2.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(q2.waiting) != 0 {
		t.Fatalf("queued at start in cluster mode: %v", q2.waiting)
	}
	if queued, err := node2.GitSyncJoined(ctx, skUser); !queued || err != nil {
		t.Fatalf("the join: %v, %v", queued, err)
	}
	if queued, err := node2.GitSyncJoined(ctx, skOther); queued || err != nil {
		t.Fatalf("the join of an account with none: %v, %v", queued, err)
	}
	failTeamSQL(e.db, "query", "FROM `addon_teams_workspace_git_syncs`", 0)
	if queued, err := node2.GitSyncJoined(ctx, skUser+1000); queued || err == nil {
		t.Fatalf("a failed read: %v, %v", queued, err)
	}
	if !slices.Equal(q2.waiting, []int64{skUser}) {
		t.Fatalf("queued after the joins: %v", q2.waiting)
	}
}

// A member reads the repositories their own connections can push to beside
// a team workspace's sync, when asked.
func TestGitSync_ATeamWorkspacesRepositories(t *testing.T) {
	gh := &fakeGitHubApp{tokens: map[int64]error{}, repos: map[int64][]string{9: {"acme/notes", "acme/skills"}}}
	gl := &fakeGitLabApp{scope: "api", projects: []string{"grp/sub/proj"}}
	e := newTeamSkillEnv(t, func(e *teamSkillEnv) {
		e.params.GitHubApp, e.params.GitLabApp, e.params.TokenKey = gh, gl, testTokenKey
	})
	tg := teamGit(e, nil)
	if err := e.params.Repository.ReplaceGitHubInstallations(e.ctx, skUser, []model.GitHubInstallation{{ID: 9, UserID: skUser, InstallationID: 9, Account: "acme"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.ConnectGitLab(e.ctx, entity.ConnectGitLabRequest{UserID: skUserStr, Code: "c", State: fmt.Sprintf("state-%d", skUser)}); err != nil {
		t.Fatal(err)
	}
	team := teamSyncReq(skUser, 0)
	if rs, err := tg.GetTeamGitSync(e.ctx, team); err != nil || rs.Repositories != nil {
		t.Fatalf("a team workspace's, not asked: %+v, %v", rs, err)
	}
	team.Repositories = true
	if rs, err := tg.GetTeamGitSync(e.ctx, team); err != nil || len(rs.Repositories) != 3 {
		t.Fatalf("a team workspace's: %+v, %v", rs, err)
	}
}

// A team workspace's sync saved and stopped writes its audit lines.
func TestAudit_TeamGitSync(t *testing.T) {
	e := newTeamSkillEnv(t)
	log := captureContentAudit(t)
	ctx := asUser(context.Background())
	tg := teamGit(e, nil)
	if _, err := tg.SaveTeamGitSync(ctx, teamSyncSave(skUser, 1, "acme/skills")); err != nil {
		t.Fatal(err)
	}
	team := map[string]any{"team_id": b62(tkTeam), "team_workspace_id": b62(tkBackend)}
	log.only(t, teamentity.AuditTeamWorkspaceGitSyncSave, with(byContentUser, with(team, map[string]any{"provider": "github"})))
	if _, err := tg.DeleteTeamGitSync(ctx, teamSyncReq(skUser, 2)); err != nil {
		t.Fatal(err)
	}
	log.only(t, teamentity.AuditTeamWorkspaceGitSyncDelete, with(byContentUser, team))
}
