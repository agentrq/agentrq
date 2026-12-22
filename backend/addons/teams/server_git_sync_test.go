// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

// repo is the repository the syncs push to, on the branch they do by
// default.
const repo, branch = "acme/skills", "agentrq"

// gitServed is the released server, with a pretend GitHub whose account acme
// Alice connected, and the runs of its Git Sync counted by whose changes they
// push.
type gitServed struct {
	*served
	mu          sync.Mutex
	begun, done map[int64]int
	// queue queues a push of what a user's changes reach.
	queue func(ctx context.Context, userID int64)
}

func serveGit(t *testing.T, o serving) *gitServed {
	t.Helper()
	g := &gitServed{begun: map[int64]int{}, done: map[int64]int{}}
	count := func(runs map[int64]int, userID int64) {
		g.mu.Lock()
		runs[userID]++
		g.mu.Unlock()
	}
	// A run asks Teams for its workspaces first, and the add-on after it for
	// its targets last.
	o.parts = func(p *addon.Parts) {
		workspaces := p.GitSync.Workspaces
		p.GitSync.Workspaces = func(ctx context.Context, userID int64) ([]int64, error) {
			count(g.begun, userID)
			return workspaces(ctx, userID)
		}
	}
	o.after = []addon.AddOn{{Name: "after", Block: "after", Defaults: []byte("enabled: false\n"), Build: func(h addon.Host) (addon.Parts, error) {
		g.queue = h.GitSyncChanged
		return addon.Parts{GitSync: &addon.GitSync{Targets: func(_ context.Context, userID int64) ([]addon.GitTarget, error) {
			count(g.done, userID)
			return nil, nil
		}}}, nil
	}}}
	g.served = serve(t, o)
	g.GitHub.Commit(repo, "main", map[string]string{"README.md": "# skills"})
	g.ConnectGitHub(alice, "acme")
	return g
}

// synced makes a change of user's skills, and waits until it was pushed.
func (g *gitServed) synced(user int64, change func()) {
	g.t.Helper()
	g.settle(user)
	change()
	g.settle(user)
}

// settle waits until what user changed so far was pushed: until a run queued
// now is over. It queues one only when none is running, so that no two push
// at once, and twice, for a run that was just beginning.
func (g *gitServed) settle(user int64) {
	g.t.Helper()
	for range 2 {
		before := g.over(user, 0)
		g.queue(context.Background(), user)
		g.over(user, before+1)
	}
}

// over waits until at least runs of user's pushes began and each is over, and
// answers how many did.
func (g *gitServed) over(user int64, runs int) int {
	g.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		g.mu.Lock()
		begun, done := g.begun[user], g.done[user]
		g.mu.Unlock()
		if begun >= runs && begun == done {
			return begun
		}
	}
	g.t.Fatalf("not %d pushes of %d's changes were over", runs, user)
	return 0
}

// wantPushCounted is wantCounted, a push that failed again and again counted
// once: each run tries it again.
func (g *gitServed) wantPushCounted(actions ...string) {
	g.t.Helper()
	g.served.mu.Lock()
	g.counted = slices.Compact(g.counted)
	g.served.mu.Unlock()
	g.wantCounted(actions...)
}

// wantPushed wants the branch to hold the skills and memories files alone,
// and to have been pushed to pushes times.
func (g *gitServed) wantPushed(when string, pushes int, files ...string) {
	g.t.Helper()
	got := []string{}
	for p := range g.GitHub.Files(repo, branch) {
		if strings.HasPrefix(p, ".agentrq/skills/") || strings.HasPrefix(p, ".agentrq/memories/") {
			got = append(got, strings.TrimPrefix(p, ".agentrq/"))
		}
	}
	slices.Sort(got)
	slices.Sort(files)
	if n := g.GitHub.Commits(repo, branch); !slices.Equal(got, files) || n != pushes {
		g.t.Errorf("%s the branch holds %v after %d pushes, want %v after %d", when, got, n, files, pushes)
	}
}

// claim is what a sync claims of the branch: each skill and memory by its
// path, with the add-on that gave it, "" for the server's own.
func (g *gitServed) claim(id int64) map[string]string {
	g.t.Helper()
	type entry struct{ Path, By string }
	var c struct {
		Capabilities struct{ Skills, Memory []entry }
	}
	raw := g.GitHub.Files(repo, branch)[".agentrq/syncs/"+b62(id)+".json"]
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		g.t.Fatalf("the claim of %d is %q", id, raw)
	}
	out := map[string]string{}
	for _, e := range append(c.Capabilities.Skills, c.Capabilities.Memory...) {
		out[strings.TrimPrefix(e.Path, ".agentrq/")] = e.By
	}
	return out
}

// byTeams is Teams as a claim names it.
const byTeams = "teams"

func skillDir(of int64, name string) string { return "skills/" + b62(of) + "/" + name }

// syncWorkspace sets alpha's own sync, by its page, and answers how its first
// push went.
func (g *gitServed) syncWorkspace() any {
	g.t.Helper()
	path := "/workspaces/" + b62(alpha) + "/git-sync"
	g.synced(alice, func() { g.ok(alice, "PUT", path, `{"provider":"github","repo":"`+repo+`"}`) })
	return g.ok(alice, "GET", path, "")
}

func syncPath(teamWorkspace int64) string {
	return teamPath("/team-workspaces/" + b62(teamWorkspace) + "/git-sync")
}

// syncTeam sets a team workspace's sync, as user, on the team's version.
func (g *gitServed) syncTeam(user, teamWorkspace int64, version int) any {
	g.t.Helper()
	return g.ok(user, "PUT", syncPath(teamWorkspace), `{"provider":"github","repo":" `+repo+`.git ","version":`+strconv.Itoa(version)+`}`)
}

// A workspace's push has the team skills it is opted into, under their team
// workspace's folder, listed as the Teams add-on's; a teammate's change
// pushes it too.
func TestServer_AWorkspacesPushHasItsTeamSkills(t *testing.T) {
	g := serveGit(t, serving{})
	g.keep(alpha, "skill://deploy", md("deploy", "Deploys."))
	g.keep(beta, "skill://elsewhere", md("elsewhere", "Not on here."))
	g.save(alpha, "skill://team-only", md("team-only", "About team-only."), 0)
	g.save(alpha, "skill://deploy-team", md("deploy-team", "About deploy-team."), 0)

	if got := g.syncWorkspace(); at(got, "enabled") != true || at(got, "lastError") != nil || at(got, "lastCommit") == nil {
		t.Fatalf("setting alpha's sync answered %v", got)
	}
	file := func(of int64, name string) string { return skillDir(of, name) + "/SKILL.md" }
	mine, only, team := file(alice, "deploy"), file(backend, "team-only"), file(backend, "deploy-team")
	g.wantPushed("at first", 2, mine, only, team)
	if got, want := g.claim(alpha), map[string]string{skillDir(alice, "deploy"): "", skillDir(backend, "team-only"): byTeams, skillDir(backend, "deploy-team"): byTeams}; !maps.Equal(got, want) {
		t.Errorf("alpha claims %v, want %v", got, want)
	}
	if got := g.GitHub.Files(repo, branch)[".agentrq/"+only]; got != md("team-only", "About team-only.") {
		t.Errorf("the team's skill was pushed as %q", got)
	}

	// A teammate's new team skill pushes the workspace shared with their
	// team; opted out of one, the workspace pushes without it.
	g.synced(bob, func() { g.save(theirs, "skill://theirs", md("theirs", "About theirs."), 0) })
	g.wantPushed("after a teammate's change", 3, mine, only, team, file(backend, "theirs"))
	g.synced(alice, func() {
		g.ok(alice, "PUT", "/workspaces/"+b62(alpha)+"/team-skills/"+g.teamSkillID("team-only"), `{"on":false}`)
	})
	g.wantPushed("opted out of one", 4, mine, team, file(backend, "theirs"))
}

// A workspace shared with a team pushes a teammate's memory as the Teams
// add-on's, so the branch keeps it while Teams is off; what a claim from
// before add-ons took part lists outside the sync's own folders is Teams'.
func TestServer_APushHasATeammatesMemory(t *testing.T) {
	g := serveGit(t, serving{})
	memory := func(user, ws int64) string { return "memories/" + b62(user) + "/" + b62(ws) + "/memory.md" }
	gone := memory(dave, daves)
	g.GitHub.Commit(repo, branch, map[string]string{
		".agentrq/" + gone: "from before",
		".agentrq/syncs/" + b62(alpha) + ".json": `{"name":"agentrq","description":"","capabilities":{"skills":[],"memory":[{"id":"` +
			strings.TrimPrefix(gone, "memories/") + `","path":".agentrq/` + gone + `"}]}}`,
	})
	for i, m := range [][2]int64{{alice, alpha}, {bob, theirs}} {
		g.exec("INSERT INTO memories (id, user_id, workspace_id, name, content, version, created_at, updated_at) VALUES (?, ?, ?, 'memory.md', ?, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)", 901+i, m[0], m[1], "of "+b62(m[0]))
	}
	g.syncWorkspace()
	mine, bobs := memory(alice, alpha), memory(bob, theirs)
	if got, want := g.claim(alpha), map[string]string{mine: "", bobs: byTeams}; !maps.Equal(got, want) {
		t.Errorf("alpha claims %v, want %v", got, want)
	}
	files := g.GitHub.Files(repo, branch)
	if files[".agentrq/"+mine] != "of "+b62(alice) || files[".agentrq/"+bobs] != "of "+b62(bob) {
		t.Errorf("the memories were pushed as %v", files)
	}
	if _, kept := files[".agentrq/"+gone]; kept {
		t.Error("a memory of Teams' from an old claim, which it gives no more, is kept")
	}
}

// A workspace whose team skills cannot be read pushes nothing, and its sync
// says why.
func TestServer_APushWithoutItsTeamSkills(t *testing.T) {
	g := serveGit(t, serving{})
	g.keep(alpha, "skill://deploy", md("deploy", "Deploys."))
	g.syncWorkspace()
	g.synced(alice, func() {
		g.FailDB(func(op string, tx *gorm.DB) error {
			if op == "row" && strings.Contains(tx.Statement.SQL.String(), "opted_in") {
				return errors.New(errInjected)
			}
			return nil
		})
		g.keep(alpha, "skill://deploy/notes.md", "changed")
	})
	g.FailDB(nil)
	g.wantPushed("with the team's skills unread", 2, skillDir(alice, "deploy")+"/SKILL.md")
	if got, _ := at(g.ok(alice, "GET", "/workspaces/"+b62(alpha)+"/git-sync", ""), "lastError").(string); !strings.Contains(got, errInjected) {
		t.Errorf("alpha's sync says %q", got)
	}
}

// A member sets a team workspace's sync from the team's version, and its
// skills are pushed with that member's connection, after their change or a
// teammate's; it stops pushing once they leave the team.
func TestServer_ATeamWorkspacesGitSync(t *testing.T) {
	g := serveGit(t, serving{})
	g.save(alpha, "skill://team-only", md("team-only", "About team-only."), 0)
	path := syncPath(backend)
	if got := g.ok(bob, "GET", path, ""); at(got, "enabled") != false {
		t.Errorf("before it is set the sync is %v", got)
	}
	g.refuses(alice, "GET", "/teams/"+b62(ops)+"/team-workspaces/"+b62(infra)+"/git-sync", "", http.StatusNotFound, "")
	g.refuses(alice, "PUT", path, `{"provider":"svn","repo":"a/b","version":1}`, http.StatusUnprocessableEntity, "GitHub or GitLab")
	if status, body := g.Call(alice, "PUT", path, `{"provider":"github","repo":"`+repo+`","version":7}`); status != http.StatusConflict || !strings.Contains(body, `"version":1`) {
		t.Errorf("setting it from a replaced version answered %d %s", status, body)
	}

	g.wantCounted()
	g.synced(alice, func() {
		if got := g.syncTeam(alice, backend, 1); at(got, "enabled") != true || at(got, "version") != float64(2) || at(got, "repo") != repo || at(got, "branch") != branch {
			t.Errorf("setting it answered %v", got)
		}
	})
	g.wantCounted(teamentity.CountTeamGitSyncSave, teamentity.CountTeamGitSyncPush+" "+addon.GitPushSuccess)
	only, second := skillDir(backend, "team-only")+"/SKILL.md", skillDir(backend, "second")+"/SKILL.md"
	g.wantPushed("once set", 2, only)
	if got := g.claim(backend); !maps.Equal(got, map[string]string{skillDir(backend, "team-only"): byTeams}) {
		t.Errorf("backend claims %v", got)
	}
	if got := g.ok(bob, "GET", path, ""); at(got, "lastCommit") == nil || at(got, "lastError") != nil {
		t.Errorf("a teammate reads the sync as %v", got)
	}

	// A change that is none of the team's pushes nothing; a teammate's team
	// skill does.
	g.synced(bob, func() { g.keep(theirs, "skill://own", md("own", "Bob's.")) })
	g.wantPushed("with nothing changed", 2, only)
	g.synced(bob, func() { g.save(theirs, "skill://second", md("second", "About second."), 0) })
	g.wantPushed("after a teammate's skill", 3, only, second)
	g.wantCounted(teamentity.CountTeamGitSyncPush + " " + addon.GitPushSuccess)

	// The member who set it is out of the team: it pushes nothing, and says
	// why.
	g.exec("DELETE FROM addon_teams_members WHERE team_id = ? AND user_id = ?", core, alice)
	g.synced(bob, func() { g.save(theirs, "skill://third", md("third", "About third."), 0) })
	g.wantPushed("after Alice left", 3, only, second)
	if got, _ := at(g.ok(bob, "GET", path, ""), "lastError").(string); !strings.Contains(got, "no longer in the team") {
		t.Errorf("after Alice left the sync says %q", got)
	}
	g.wantPushCounted(teamentity.CountTeamGitSyncPush + " " + addon.GitPushFailed)

	// A teammate sets it again, and stops it.
	g.ConnectGitHub(bob, "acme")
	g.synced(bob, func() {
		if got := g.syncTeam(bob, backend, 2); at(got, "version") != float64(3) {
			t.Errorf("setting it again answered %v", got)
		}
	})
	g.wantPushed("once Bob set it", 4, only, second, skillDir(backend, "third")+"/SKILL.md")
	g.refuses(bob, "DELETE", path+"?version=2", "", http.StatusConflict, "")
	if got := g.ok(bob, "DELETE", path+"?version=3", ""); at(got, "version") != float64(4) {
		t.Errorf("stopping it answered %v", got)
	}
	g.refuses(bob, "DELETE", path+"?version=4", "", http.StatusNotFound, "")
}

// Two team workspaces of one team, each with a skill of one name, syncing to
// one branch: each pushes its own folder, so neither overwrites the other's.
func TestServer_TeamWorkspacesShareABranch(t *testing.T) {
	g := serveGit(t, serving{})
	g.save(alpha, "skill://deploy", md("deploy", "Deploys the backend."), 0)
	g.save(beta, "skill://deploy", md("deploy", "Deploys the docs."), 0)
	g.synced(alice, func() { g.syncTeam(alice, backend, 1) })
	g.synced(alice, func() { g.syncTeam(alice, docs, 2) })
	inBackend, inDocs := skillDir(backend, "deploy")+"/SKILL.md", skillDir(docs, "deploy")+"/SKILL.md"
	g.wantPushed("with both set", 3, inBackend, inDocs)
	files := g.GitHub.Files(repo, branch)
	if !strings.Contains(files[".agentrq/"+inBackend], "Deploys the backend.") || !strings.Contains(files[".agentrq/"+inDocs], "Deploys the docs.") {
		t.Errorf("the branch holds %v", files)
	}
}

// A team workspace's sync whose skills do not read says so, and pushes once
// they do; one whose own row does not read or write is refused.
func TestServer_ATeamWorkspacesGitSyncFailures(t *testing.T) {
	g := serveGit(t, serving{})
	g.save(alpha, "skill://team-only", md("team-only", "About team-only."), 0)
	failing := func(text string) {
		g.FailDB(func(op string, tx *gorm.DB) error {
			if strings.Contains(tx.Statement.Table+" "+tx.Statement.SQL.String(), text) {
				return errors.New(errInjected)
			}
			return nil
		})
	}
	g.synced(alice, func() { g.syncTeam(alice, backend, 1) })
	path, only := syncPath(backend), skillDir(backend, "team-only")+"/SKILL.md"

	failing("addon_teams_skills")
	g.settle(alice)
	g.FailDB(nil)
	g.wantPushed("with the team's skills unread", 2, only)
	if got, _ := at(g.ok(alice, "GET", path, ""), "lastError").(string); !strings.Contains(got, errInjected) {
		t.Errorf("the sync says %q", got)
	}
	g.synced(alice, func() { g.save(alpha, "skill://second", md("second", "About second."), 0) })
	g.wantPushed("once they read", 3, only, skillDir(backend, "second")+"/SKILL.md")

	failing("addon_teams_workspace_git_syncs")
	for what, c := range map[string][2]string{"reading": {"GET", ""}, "setting": {"PUT", `{"provider":"github","repo":"acme/other","version":2}`}} {
		if status, body := g.Call(alice, c[0], path, c[1]); status != http.StatusInternalServerError {
			t.Errorf("%s a sync that does not answered %d %s", what, status, body)
		}
	}
	if status, body := g.Call(alice, "DELETE", path+"?version=2", ""); status != http.StatusInternalServerError {
		t.Errorf("stopping a sync that does not write answered %d %s", status, body)
	}
}

// A team workspace's sync whose last push failed is pushed again when the
// server starts.
func TestServer_ATeamWorkspacesFailedPushIsRetried(t *testing.T) {
	s := serve(t, serving{empty: true, host: func(h *addon.Host) {
		// As a server that stopped after a failed push leaves it.
		for _, row := range []any{&teammodel.Team{ID: core, Name: "core", Version: 1}, &teammodel.TeamMember{ID: 1, TeamID: core, UserID: alice},
			&teammodel.TeamWorkspace{ID: backend, TeamID: core, Name: "backend", NameKey: "backend", Version: 1},
			&teammodel.TeamWorkspaceGitSync{ID: 78, TeamID: core, TeamWorkspaceID: backend, UserID: alice, Provider: "github", Repo: repo, Branch: branch, LastError: "boom"}} {
			if err := h.DB(context.Background()).Create(row).Error; err != nil {
				t.Error(err)
			}
		}
	}})
	s.AddUser(alice, "Alice")
	var got string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && (got == "" || got == "boom"); time.Sleep(2 * time.Millisecond) {
		got, _ = at(s.ok(alice, "GET", syncPath(backend), ""), "lastError").(string)
	}
	if got == "" || got == "boom" {
		t.Errorf("the sync was not tried again: %q", got)
	}
}

// A member reads the repositories their own connections can push to beside a
// team workspace's sync, when asked.
func TestServer_ATeamWorkspacesRepositories(t *testing.T) {
	g := serveGit(t, serving{})
	g.GitHub.Commit("acme/notes", "main", map[string]string{"a": "a"})
	g.GitHub.Commit("others/theirs", "main", map[string]string{"a": "a"})
	g.GitLab.Commit("grp/sub/proj", "main", map[string]string{"a": "a"})
	g.ConnectGitLab(alice)
	if got := g.ok(alice, "GET", syncPath(backend), ""); at(got, "repositories") != nil {
		t.Errorf("not asked, it lists %v", got)
	}
	got := each(g.ok(alice, "GET", syncPath(backend)+"?repositories=true", ""), "repo", "repositories")
	if slices.Sort(got); !slices.Equal(got, []string{"acme/notes", repo, "grp/sub/proj"}) {
		t.Errorf("Alice may push to %v", got)
	}
	if got := g.ok(bob, "GET", syncPath(backend)+"?repositories=true", ""); at(got, "repositories", 0) != nil {
		t.Errorf("Bob, who connected neither, may push to %v", got)
	}
}

// A team workspace's sync set and stopped writes its audit lines.
func TestServer_ATeamWorkspacesGitSyncIsAudited(t *testing.T) {
	g := serveGit(t, serving{})
	team := map[string]any{"actor": "user", "request_source": "api", "user_id": b62(alice), "team_id": b62(core), "team_workspace_id": b62(backend)}
	g.syncTeam(alice, backend, 1)
	saved := maps.Clone(team)
	saved["provider"] = "github"
	g.wantAudit(teamentity.AuditTeamWorkspaceGitSyncSave, saved)
	g.ok(alice, "DELETE", syncPath(backend)+"?version=2", "")
	g.wantAudit(teamentity.AuditTeamWorkspaceGitSyncDelete, team)
}
