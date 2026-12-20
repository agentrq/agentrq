// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
)

// fakePusher records each push, and answers as res and err say.
type fakePusher struct {
	mu     sync.Mutex
	pushes []gitsync.Target
	files  map[string][]byte
	snap   gitsync.Snapshot
	snaps  []gitsync.Snapshot
	res    gitsync.Result
	err    error
}

func (f *fakePusher) Push(_ context.Context, t gitsync.Target, snap gitsync.Snapshot, _ string) (gitsync.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, t)
	f.files, f.snap = snap.Files, snap
	f.snaps = append(f.snaps, snap)
	return f.res, f.err
}

func (f *fakePusher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pushes)
}

// gitEvents records the git sync events published, and each push's
// outcome.
type gitEvents struct {
	pubsub.Service
	mu       sync.Mutex
	actions  []entity.Action
	outcomes []string
}

func (p *gitEvents) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e, ok := req.Event.(entity.CRUDEvent); ok {
		p.actions = append(p.actions, e.Action)
		if e.Action == entity.ActionGitSyncPush || e.Action == entity.ActionTeamGitSyncPush {
			p.outcomes = append(p.outcomes, e.SubAction)
		}
	}
	return &pubsub.PublishResponse{}, nil
}

// teamCount records a count of the Teams add-on's under the server's team
// action of its name, and a push's outcome.
func (p *gitEvents) teamCount(_ context.Context, c addon.Count) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range []entity.Action{entity.ActionTeamGitSyncSave, entity.ActionTeamGitSyncPush} {
		if a.String() != c.Action {
			continue
		}
		p.actions = append(p.actions, a)
		if a == entity.ActionTeamGitSyncPush {
			p.outcomes = append(p.outcomes, c.Outcome)
		}
	}
}

// pushOutcomes are the outcomes the pushes so far were counted under.
func (p *gitEvents) pushOutcomes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.outcomes)
}

type gitSyncEnv struct {
	*teamSkillEnv
	pusher *fakePusher
	github *fakeGitHubApp
	gitlab *fakeGitLabApp
	events *gitEvents
	// tg is the Teams add-on's team workspace git sync, over the
	// controller's adapters as the server wires it.
	tg teamgit.Controller
}

func newGitSyncEnv(t *testing.T) *gitSyncEnv {
	t.Helper()
	e := newTeamSkillEnv(t)
	if err := e.db.AutoMigrate(&model.Memory{}, &model.WorkspaceGitSync{}, &model.TeamWorkspaceGitSync{}); err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHubApp{tokens: map[int64]error{}}
	gl := &fakeGitLabApp{scope: "api"}
	p := &fakePusher{res: gitsync.Result{Changed: true, Commit: "c1", URL: "https://example/c1"}}
	ev := &gitEvents{}
	e.c.githubApp, e.c.gitlabApp, e.c.tokenKey, e.c.gitSync, e.c.pubsub = gh, gl, testTokenKey, p, ev
	// The Teams add-on takes part as the server wires it with Teams on.
	g := &gitSyncEnv{teamSkillEnv: e, pusher: p, github: gh, gitlab: gl, events: ev}
	e.c.gitSyncAddOns = gitSyncAddOns(g.teamGitSync())
	g.tg = teamgit.New(teamgit.Params{
		Store: base.TeamStore(&realDB{db: e.db}), NextID: e.c.idgen.NextID, GitTarget: AddOnGitTarget,
		GitRepositories: AddOnGitRepositories(func() AddOnGitRepositoryLister { return e.c }), GitSyncChanged: e.c.GitSyncChanged,
		Count: ev.teamCount,
	})
	return g
}

// teamGitSync is the Teams add-on's part in Git Sync, as the server wires
// it with Teams on.
func (e *gitSyncEnv) teamGitSync() []GitSyncAddOn {
	return []GitSyncAddOn{{Name: "addon_teams_teams", GitSync: teamparts.GitSync(base.TeamStore(&realDB{db: e.db}), func(ctx context.Context, skillID int64) ([]addon.SkillFile, error) {
		return e.ts.GitFiles(ctx, skillID)
	}, func(ctx context.Context, userID, teamID int64, outcome string) {
		e.events.teamCount(ctx, addon.Count{Action: entity.ActionTeamGitSyncPush.String(), UserID: userID, Outcome: outcome})
	})}}
}

func (e *gitSyncEnv) install(t *testing.T, account string, id int64) {
	t.Helper()
	if err := e.c.repository.ReplaceGitHubInstallations(e.ctx, skUser, []model.GitHubInstallation{{ID: id, UserID: skUser, InstallationID: id, Account: account}}); err != nil {
		t.Fatal(err)
	}
}

func (e *gitSyncEnv) remember(t *testing.T, name, content string, version int64) {
	t.Helper()
	if _, err := e.c.repository.SaveMemory(e.ctx, model.Memory{ID: e.c.idgen.NextID(), UserID: skUser, WorkspaceID: skWS, Name: name, Content: content, Version: version}); err != nil {
		t.Fatal(err)
	}
}

func (e *gitSyncEnv) syncReq() entity.GitSyncRequest {
	return entity.GitSyncRequest{WorkspaceID: skWS, UserID: skUserStr}
}

func (e *gitSyncEnv) saveGitHub(t *testing.T) *entity.GitSyncResponse {
	t.Helper()
	return e.saveAndPush(t, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "github", Repo: " acme/notes.git ", Branch: ""})
}

// saveAndPush saves the sync, then makes the push the save queues.
func (e *gitSyncEnv) saveAndPush(t *testing.T, rq entity.SaveGitSyncRequest) *entity.GitSyncResponse {
	t.Helper()
	if _, err := e.c.SaveGitSync(e.ctx, rq); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
		t.Fatalf("push: %v", err)
	}
	rs, err := e.c.GetGitSync(e.ctx, e.syncReq())
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// pushNow pushes the sync as a queued change does, whether or not anything
// changed since its last push; ErrNotFound when there is none.
func (e *gitSyncEnv) pushNow() (*entity.GitSyncResponse, error) {
	row, err := e.c.repository.GetWorkspaceGitSync(e.ctx, skUser, skWS)
	if err != nil {
		return &entity.GitSyncResponse{}, err
	}
	row.Digest = ""
	return gitSyncView(e.c.pushGitSync(e.ctx, row)), nil
}

func TestGitSync_PushesSkillsAndMemory(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys."))
	e.save(t, skWS, "deploy", "refs/steps.md", "step one")
	e.save(t, skWS2, "elsewhere", "SKILL.md", md("elsewhere", "Not on here."))
	e.mustCreate(t, "team-only")
	e.mustCreate(t, "deploy-team")
	e.remember(t, "memory.md", "index", 0)
	e.remember(t, "deploy-notes.md", "linked from memory.md", 0)
	e.remember(t, "a/b", "not a file name", 0)

	if rs, err := e.c.GetGitSync(e.ctx, e.syncReq()); err != nil || rs.Enabled {
		t.Fatalf("none yet: %+v, %v", rs, err)
	}

	rs := e.saveGitHub(t)
	if !rs.Enabled || rs.Repo != "acme/notes" || rs.Branch != DefaultGitSyncBranch || rs.LastCommit != "c1" || rs.LastURL != "https://example/c1" || rs.LastError != "" || rs.LastSyncedAt == nil {
		t.Fatalf("after saving: %+v", rs)
	}
	if got := e.pusher.pushes[0]; got.Provider != "github" || got.Repo != "acme/notes" || got.Branch != "agentrq" || got.Token != "wtok-9-notes" {
		t.Fatalf("pushed to %+v", got)
	}
	files := e.pusher.files
	mine, team := ".agentrq/skills/"+monoflake.ID(skUser).String(), ".agentrq/skills/"+monoflake.ID(tkBackend).String()
	memories := ".agentrq/memories/" + monoflake.ID(skUser).String() + "/" + monoflake.ID(skWS).String()
	if string(files[memories+"/memory.md"]) != "index" || string(files[memories+"/deploy-notes.md"]) != "linked from memory.md" || string(files[mine+"/deploy/refs/steps.md"]) != "step one" || files[team+"/team-only/SKILL.md"] == nil {
		t.Fatalf("files %v", keys(files))
	}
	if _, ok := files[mine+"/elsewhere/SKILL.md"]; ok {
		t.Fatal("a skill off in the workspace was pushed")
	}
	if len(files) != 6 {
		t.Fatalf("files %v", keys(files))
	}
	snap := e.pusher.snap
	// The team skill is listed as the teams' part, which is on.
	if !slices.Contains(snap.Skills, gitsync.Entry{ID: "team-only", Path: team + "/team-only", By: "addon_teams_teams"}) || !slices.Equal(snap.Contributors, []string{"addon_teams_teams"}) {
		t.Fatalf("the team skill and contributors: %+v, %v", snap.Skills, snap.Contributors)
	}
	if snap.ID != monoflake.ID(skWS).String() || len(snap.Skills) != 3 || !slices.Contains(snap.Skills, gitsync.Entry{ID: "deploy", Path: mine + "/deploy"}) ||
		len(snap.Memory) != 2 || snap.Memory[1] != (gitsync.Entry{ID: strings.TrimPrefix(memories, ".agentrq/memories/") + "/memory.md", Path: memories + "/memory.md"}) {
		t.Fatalf("snapshot %+v", snap)
	}
	if n := len(e.events.actions); n < 2 || e.events.actions[n-2] != entity.ActionGitSyncSave || e.events.actions[n-1] != entity.ActionGitSyncPush {
		t.Fatalf("events %v", e.events.actions)
	}
	if got := e.events.pushOutcomes(); !slices.Equal(got, []string{entity.GitSyncPushSuccess}) {
		t.Fatalf("push outcomes %v", got)
	}

	// A queued sync with nothing changed pushes nothing.
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 1 {
		t.Fatalf("unchanged: %v, %d pushes", err, e.pusher.count())
	}
	// A memory saved is pushed; a branch that already holds it makes no commit.
	e.remember(t, "memory.md", "index v2", 1)
	e.pusher.res = gitsync.Result{}
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 2 {
		t.Fatalf("changed: %v, %d pushes", err, e.pusher.count())
	}
	if rs, _ := e.c.GetGitSync(e.ctx, e.syncReq()); rs.LastCommit != "c1" {
		t.Fatalf("a push with no commit replaced the last commit: %+v", rs)
	}
	// Sync now pushes whatever changed.
	if _, err := e.pushNow(); err != nil || e.pusher.count() != 3 {
		t.Fatalf("sync now: %v, %d pushes", err, e.pusher.count())
	}

	if err := e.c.DeleteGitSync(e.ctx, e.syncReq()); err != nil {
		t.Fatal(err)
	}
	if err := e.c.DeleteGitSync(e.ctx, e.syncReq()); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("a second delete: %v", err)
	}
	if _, err := e.pushNow(); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("sync now without one: %v", err)
	}
}

// Shared with a team, the push holds each member's memory the workspace
// reads, under their own id, and a teammate's change pushes it.
func TestGitSync_TeamMemory(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.remember(t, "memory.md", "mine", 0)
	for _, m := range []model.Memory{
		{ID: 901, UserID: skOther, WorkspaceID: skForgn, Name: "memory.md", Content: "theirs"},
		// The owner's other workspace in the team, in a folder of its own.
		{ID: 902, UserID: skUser, WorkspaceID: skWS2, Name: "memory.md", Content: "elsewhere"},
		{ID: 903, UserID: skUser, WorkspaceID: skWS2, Name: "notes.md", Content: "other notes"},
	} {
		if _, err := e.c.repository.SaveMemory(e.ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	e.c.memoryPeers = func(_ context.Context, userID, workspaceID int64) ([]addon.MemoryPeer, error) {
		if userID != skUser || workspaceID != skWS {
			t.Errorf("peers of %d in %d", userID, workspaceID)
		}
		return []addon.MemoryPeer{{UserID: skUser, WorkspaceID: skWS2}, {UserID: skOther, WorkspaceID: skForgn}, {UserID: skUser, WorkspaceID: skWS}}, nil
	}
	e.saveGitHub(t)
	at := func(user, ws int64) string {
		return ".agentrq/memories/" + monoflake.ID(user).String() + "/" + monoflake.ID(ws).String()
	}
	mine, other, theirs := at(skUser, skWS), at(skUser, skWS2), at(skOther, skForgn)
	if f := e.pusher.files; string(f[mine+"/memory.md"]) != "mine" || string(f[other+"/memory.md"]) != "elsewhere" || string(f[other+"/notes.md"]) != "other notes" || string(f[theirs+"/memory.md"]) != "theirs" {
		t.Fatalf("files %v", keys(f))
	}

	// The teammate's memory changes: their queued change pushes the sync.
	if _, err := e.c.repository.SaveMemory(e.ctx, model.Memory{ID: 901, UserID: skOther, WorkspaceID: skForgn, Name: "memory.md", Content: "theirs v2", Version: 1}); err != nil {
		t.Fatal(err)
	}
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 || string(e.pusher.files[theirs+"/memory.md"]) != "theirs v2" {
		t.Fatalf("a teammate's change: %v, %d pushes", err, e.pusher.count())
	}

	e.c.memoryPeers = func(context.Context, int64, int64) ([]addon.MemoryPeer, error) {
		return nil, errors.New("peers unread")
	}
	if rs, _ := e.pushNow(); rs.LastError != "peers unread" {
		t.Fatalf("peers unread: %+v", rs)
	}
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestGitSync_RefusesBadTargets(t *testing.T) {
	e := newGitSyncEnv(t)
	for _, rq := range []entity.SaveGitSyncRequest{
		{Provider: "bitbucket", Repo: "o/r"},
		{Provider: "github", Repo: "a/b/c"},
		{Provider: "gitlab", Repo: "nope"},
		{Provider: "github", Repo: "o/r", Branch: "a..b"},
	} {
		rq.WorkspaceID, rq.UserID = skWS, skUserStr
		var se *SkillError
		if _, err := e.c.SaveGitSync(e.ctx, rq); !errors.As(err, &se) || se.Kind != SkillInvalid {
			t.Errorf("%+v: %v", rq, err)
		}
	}
	// Another account's workspace is not there.
	for _, err := range []error{
		func() error {
			_, err := e.c.GetGitSync(e.ctx, entity.GitSyncRequest{WorkspaceID: skForgn, UserID: skUserStr})
			return err
		}(),
		func() error {
			_, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skForgn, UserID: skUserStr, Provider: "github", Repo: "o/r"})
			return err
		}(),
		e.c.DeleteGitSync(e.ctx, entity.GitSyncRequest{WorkspaceID: skForgn, UserID: skUserStr}),
	} {
		if !errors.Is(err, base.ErrNotFound) {
			t.Errorf("a foreign workspace: %v", err)
		}
	}
}

func TestGitSync_GitHubAccess(t *testing.T) {
	e := newGitSyncEnv(t)
	lastError := func() string {
		rs, err := e.c.GetGitSync(e.ctx, e.syncReq())
		if err != nil {
			t.Fatal(err)
		}
		return rs.LastError
	}

	// No installation on the owner.
	e.install(t, "someone-else", 3)
	if rs := e.saveGitHub(t); !strings.Contains(rs.LastError, "connect GitHub and give the GitHub App access to acme/notes") || e.pusher.count() != 0 {
		t.Fatalf("no installation: %+v", rs)
	}

	// An installation that does not cover the repository, then one gone.
	e.install(t, "acme", 9)
	e.github.tokens[9] = githubapp.ErrRepoNotCovered
	if _, _ = e.pushNow(); !strings.Contains(lastError(), "write its contents") {
		t.Fatalf("not covered: %q", lastError())
	}
	e.github.tokens[9] = githubapp.ErrInstallationGone
	_, _ = e.pushNow()
	if rows, _ := e.c.repository.ListGitHubInstallations(e.ctx, skUser); len(rows) != 0 {
		t.Fatalf("a gone installation was kept: %+v", rows)
	}
	e.install(t, "acme", 9)
	e.github.tokens[9] = errors.New("GitHub answered 500")
	if _, _ = e.pushNow(); lastError() != "GitHub answered 500" {
		t.Fatalf("a failing mint: %q", lastError())
	}

	// The app turned off.
	e.github.off = true
	if _, _ = e.pushNow(); lastError() != githubapp.ErrDisabled.Error() {
		t.Fatalf("app off: %q", lastError())
	}
	e.github.off = false

	// A push that fails keeps the error, cut to fit, and pushes again next
	// time even with nothing changed.
	delete(e.github.tokens, 9)
	e.pusher.err = errors.New(strings.Repeat("x", 600))
	_, _ = e.pushNow()
	if len(lastError()) != maxGitSyncError {
		t.Fatalf("error kept %d bytes", len(lastError()))
	}
	n := e.pusher.count()
	e.pusher.err = nil
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != n+1 || lastError() != "" {
		t.Fatalf("after a failure: %v, %d pushes, %q", err, e.pusher.count(), lastError())
	}

	// No push service at all.
	e.c.gitSync = nil
	if _, _ = e.pushNow(); !strings.Contains(lastError(), "not available") {
		t.Fatalf("no push service: %q", lastError())
	}
}

func TestGitSync_GitLabAccess(t *testing.T) {
	e := newGitSyncEnv(t)
	save := func() *entity.GitSyncResponse {
		t.Helper()
		return e.saveAndPush(t, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "gitlab", Repo: "grp/sub/proj", Branch: "sync"})
	}
	if rs := save(); !strings.Contains(rs.LastError, "connect GitLab with write access to push to gitlab.example") {
		t.Fatalf("not connected: %+v", rs)
	}

	// Connected for imports only.
	e.gitlab.scope = "read_api"
	if rs := e.connectGitLab(t); rs.CanWrite || !strings.Contains(rs.WriteAuthorizeURL, "scope=api") {
		t.Fatalf("read-only connection: %+v", rs)
	}
	if rs := save(); !strings.Contains(rs.LastError, "write access") {
		t.Fatalf("read-only connection: %+v", rs)
	}

	e.gitlab.scope = "read_api api"
	if rs := e.connectGitLab(t); !rs.CanWrite {
		t.Fatalf("write connection: %+v", rs)
	}
	if rs := save(); rs.LastError != "" || e.pusher.pushes[0] != (gitsync.Target{Provider: "gitlab", Host: "gitlab.example", Repo: "grp/sub/proj", Branch: "sync", Token: "a2"}) {
		t.Fatalf("pushed %+v: %+v", e.pusher.pushes, rs)
	}

	// A connection whose token can no longer be read.
	if err := e.db.Model(&model.GitLabConnection{}).Where("user_id = ?", skUser).Update("access_token", "garbled").Error; err != nil {
		t.Fatal(err)
	}
	if rs, _ := e.pushNow(); !strings.Contains(rs.LastError, "no longer works") {
		t.Fatalf("garbled token: %+v", rs)
	}

	// GitLab turned off.
	e.gitlab.off = true
	if rs, _ := e.pushNow(); !strings.Contains(rs.LastError, "write access") {
		t.Fatalf("GitLab off: %+v", rs)
	}
}

// fakeFQ is a file queue that pops what pops holds, then nothing, and
// whose pushes fail with pushErr.
type fakeFQ struct {
	fq.FileQueue
	mu      sync.Mutex
	pops    []fakePop
	pushErr error
	added   []int64
}

type fakePop struct {
	data []byte
	err  error
}

func (q *fakeFQ) Push(_ context.Context, _ uint8, data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pushErr != nil {
		return q.pushErr
	}
	q.added = append(q.added, int64(binary.BigEndian.Uint64(data)))
	return nil
}

func (q *fakeFQ) Pop(context.Context, uint8) ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pops) == 0 {
		return nil, fq.ErrEmpty
	}
	p := q.pops[0]
	q.pops = q.pops[1:]
	return p.data, p.err
}

func (q *fakeFQ) queued() []int64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.added)
}

func account(id int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(id)) }

func TestGitSync_Queue(t *testing.T) {
	e := newGitSyncEnv(t)

	// Without a queue, or a push service, nothing starts and nothing queues.
	if err := e.c.StartGitSync(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.c.GitSyncChanged(e.ctx, skUser)

	// A sync whose last push failed before the restart is queued at start.
	if err := e.db.Create(&model.WorkspaceGitSync{ID: 77, UserID: skOther, WorkspaceID: skForgn, Provider: "github", Repo: "o/r", Branch: "agentrq", LastError: "rate limited"}).Error; err != nil {
		t.Fatal(err)
	}
	q := &fakeFQ{}
	stopped, stop := context.WithCancel(e.ctx)
	t.Cleanup(stop)
	e.c.gitQueue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
	if err := e.c.StartGitSync(stopped); err != nil {
		t.Fatal(err)
	}
	if got := q.queued(); !slices.Equal(got, []int64{skOther}) {
		t.Fatalf("queued at start %v", got)
	}
	// Queued once while it waits; an account of none queues nothing.
	e.c.GitSyncChanged(e.ctx, skUser)
	e.c.GitSyncChanged(e.ctx, skUser)
	e.c.GitSyncChanged(e.ctx, 0)
	if got := q.queued(); len(got) != 2 {
		t.Fatalf("queued %v", got)
	}
	// Saving queues the first push.
	e.c.gitSyncPending.Delete(skUser)
	if _, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "github", Repo: "o/r"}); err != nil {
		t.Fatal(err)
	}
	if got := q.queued(); len(got) != 3 || got[2] != skUser {
		t.Fatalf("queued after a save %v", got)
	}
	// A queue that cannot take it fails open: the account is forgotten, so
	// the next change queues it again.
	e.c.gitSyncPending.Delete(skUser)
	q.pushErr = errors.New("disk full")
	e.c.GitSyncChanged(e.ctx, skUser)
	q.pushErr = nil
	e.c.GitSyncChanged(e.ctx, skUser)
	if got := q.queued(); len(got) != 4 {
		t.Fatalf("queued %v", got)
	}

	// The failed syncs unread at start.
	failTeamSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
	if err := e.c.StartGitSync(stopped); err == nil {
		t.Fatal("failed syncs unread")
	}
}

// A worker pushes what it pops, skips what is not an account, carries on
// after a failed read, and stops when the queue closes or ctx ends.
func TestGitSync_Worker(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	e.remember(t, "memory.md", "changed", 0)
	notify := make(chan struct{}, 1)
	notify <- struct{}{}
	q := &fakeFQ{pops: []fakePop{
		{data: []byte("bad")},
		{err: errors.New("disk")}, // waits, woken at once by notify
		{data: account(skUser)},
		{err: fq.ErrEmpty}, // waits a poll
		{err: fq.ErrClosed},
	}}
	e.c.gitQueue, e.c.gitSyncNotify = q, notify
	done := make(chan struct{})
	go func() { e.c.runGitSync(e.ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not stop when the queue closed")
	}
	if e.pusher.count() != 2 {
		t.Fatalf("%d pushes", e.pusher.count())
	}

	// A listing that fails is logged, and the worker goes on.
	failTeamSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
	q.pops = []fakePop{{data: account(skUser)}, {err: fq.ErrClosed}}
	e.c.runGitSync(e.ctx)

	// The worker stops while it waits, when ctx ends.
	ctx, cancel := context.WithTimeout(e.ctx, 50*time.Millisecond)
	defer cancel()
	e.c.gitSyncNotify = nil
	e.c.runGitSync(ctx)
}

func TestGitSync_RealQueuePushesAfterAChange(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: GitSyncQueues})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer func() { cancel(); q.Close(e.ctx) }()
	e.c.gitQueue, e.c.gitSyncNotify, e.c.gitSyncDelay = q, make(chan struct{}, 1), time.Millisecond
	if err := e.c.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	e.save(t, skWS, "fresh", "SKILL.md", md("fresh", "New."))
	e.c.GitSyncChanged(e.ctx, skUser)
	for deadline := time.Now().Add(5 * time.Second); e.pusher.count() < 2 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if e.pusher.count() != 2 || e.pusher.files[".agentrq/skills/"+monoflake.ID(skUser).String()+"/fresh/SKILL.md"] == nil {
		t.Fatalf("%d pushes, files %v", e.pusher.count(), keys(e.pusher.files))
	}
}

// A rate limit opens the breaker: pushes to that host wait, read nothing,
// and the account is queued again when it closes; a push that works closes
// it. With no wait asked, the wait doubles, up to its cap.
func TestGitSync_Breaker(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	q := &fakeFQ{}
	e.c.gitQueue = q
	e.c.gitSyncStarted.Store(true)

	e.pusher.err = &gitsync.RateLimitedError{RetryAfter: 100 * time.Millisecond}
	if rs, _ := e.pushNow(); !strings.Contains(rs.LastError, "asked to wait") {
		t.Fatalf("rate limited: %+v", rs)
	}
	n := e.pusher.count()
	e.pusher.err = nil
	if rs, _ := e.pushNow(); !strings.Contains(rs.LastError, "the next try is at") || e.pusher.count() != n {
		t.Fatalf("held back: %+v, %d pushes", rs, e.pusher.count())
	}
	for deadline := time.Now().Add(5 * time.Second); len(q.queued()) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := q.queued(); !slices.Equal(got, []int64{skUser}) {
		t.Fatalf("queued again %v", got)
	}
	if rs, _ := e.pushNow(); rs.LastError != "" || e.pusher.count() != n+1 {
		t.Fatalf("after the wait: %+v", rs)
	}
	if len(e.c.gitBreakers) != 0 {
		t.Fatalf("breakers left %v", e.c.gitBreakers)
	}
	// Rate limited and held back are failed pushes; the one after the wait
	// is a good one.
	if got := e.events.pushOutcomes(); !slices.Equal(got, []string{entity.GitSyncPushSuccess, entity.GitSyncPushFailed, entity.GitSyncPushFailed, entity.GitSyncPushSuccess}) {
		t.Fatalf("push outcomes %v", got)
	}

	row := model.WorkspaceGitSync{Provider: "github", UserID: skUser}
	e.c.tripGitBreaker(row, 0)
	e.c.tripGitBreaker(row, 0)
	if b := e.c.gitBreakers[gitBreakerKey(row)]; b.wait != 2*gitBreakerFirst {
		t.Fatalf("doubled to %s", b.wait)
	}
	e.c.gitBreakers[gitBreakerKey(row)] = gitBreaker{wait: gitBreakerMax}
	e.c.tripGitBreaker(row, 0)
	if b := e.c.gitBreakers[gitBreakerKey(row)]; b.wait != gitBreakerMax {
		t.Fatalf("capped at %s", b.wait)
	}
	// Another host, or account, is not held back.
	if !e.c.gitBreakerOpen(model.WorkspaceGitSync{Provider: "gitlab", UserID: skUser}).IsZero() {
		t.Fatal("GitLab held back by GitHub's limit")
	}
}

// The wait before a push ends early when the worker stops.
func TestGitSync_HandleStopsWaitingWhenCancelled(t *testing.T) {
	e := newGitSyncEnv(t)
	e.c.gitSyncDelay = time.Hour
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if err := e.c.handleGitSync(ctx, skUser); err == nil {
		t.Fatal("a cancelled read went through")
	}
}

func TestGitSync_Failures(t *testing.T) {
	setup := func(t *testing.T) *gitSyncEnv {
		e := newGitSyncEnv(t)
		e.install(t, "acme", 9)
		e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys."))
		e.remember(t, "memory.md", "index", 0)
		e.saveGitHub(t)
		return e
	}
	lastError := func(t *testing.T, e *gitSyncEnv) string {
		rs, err := e.pushNow()
		if err != nil {
			t.Fatal(err)
		}
		return rs.LastError
	}
	for _, tc := range []struct{ name, kind, sql string }{
		{"memories", "query", "FROM `memories`"},
		{"skills", "query", "FROM `skills`"},
		{"team skills", "row", "opted_in"},
		{"skill files", "query", "FROM `skill_files`"},
		{"installations", "query", "FROM `github_installations`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			failTeamSQL(e.db, tc.kind, tc.sql, 0)
			if got := lastError(t, e); !strings.Contains(got, "injected failure") {
				t.Fatalf("error %q", got)
			}
		})
	}

	t.Run("a blob gone", func(t *testing.T) {
		e := setup(t)
		if err := e.db.Model(&model.SkillFile{}).Where("1 = 1").Update("storage_id", "u-1/skill-1/missing").Error; err != nil {
			t.Fatal(err)
		}
		if got := lastError(t, e); !strings.Contains(got, "load SKILL.md of skill deploy") {
			t.Fatalf("error %q", got)
		}
	})
	t.Run("a file with a path no skill may have is left out", func(t *testing.T) {
		e := setup(t)
		if err := e.db.Create(&model.SkillFile{ID: 99, SkillID: e.skillID(t, "deploy"), Path: "../escape.md", StorageID: "x"}).Error; err != nil {
			t.Fatal(err)
		}
		if got := lastError(t, e); got != "" {
			t.Fatalf("error %q", got)
		}
		for p := range e.pusher.files {
			if strings.Contains(p, "escape") {
				t.Fatalf("pushed %s", p)
			}
		}
	})
	t.Run("gitlab connection unread", func(t *testing.T) {
		e := setup(t)
		if _, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "gitlab", Repo: "g/p"}); err != nil {
			t.Fatal(err)
		}
		failTeamSQL(e.db, "query", "FROM `gitlab_connections`", 0)
		if got := lastError(t, e); !strings.Contains(got, "injected failure") {
			t.Fatalf("error %q", got)
		}
	})
	t.Run("reads and writes of the sync", func(t *testing.T) {
		e := setup(t)
		failTeamSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
		if _, err := e.c.GetGitSync(e.ctx, e.syncReq()); err == nil {
			t.Error("get")
		}
		if err := e.c.handleGitSync(e.ctx, skUser); err == nil {
			t.Error("a queued sync")
		}
		if err := e.db.Migrator().DropTable(&model.WorkspaceGitSync{}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "github", Repo: "o/r"}); err == nil {
			t.Error("save")
		}
		// A push whose result cannot be stored still answers.
		e.c.pushGitSync(e.ctx, model.WorkspaceGitSync{ID: 1, UserID: skUser, WorkspaceID: skWS, Provider: "github", Repo: "acme/notes", Branch: "agentrq"})
	})
	t.Run("a workspace of no account", func(t *testing.T) {
		e := setup(t)
		if _, err := e.c.GetGitSync(e.ctx, entity.GitSyncRequest{WorkspaceID: skWS, UserID: ""}); err == nil {
			t.Error("no user")
		}
	})
}

func (e *gitSyncEnv) skillID(t *testing.T, name string) int64 {
	t.Helper()
	s, err := e.c.repository.GetSkill(e.ctx, skUser, name)
	if err != nil {
		t.Fatal(err)
	}
	return s.ID
}

// In cluster mode two instances on one database push each failed account
// once between them: neither retries every account at start, and each
// queues a failed account when the proxy routes it there. A clean account,
// or one already pushed meanwhile, is not queued.
func TestGitSync_ClusterRetriesOnJoinOnly(t *testing.T) {
	e := newGitSyncEnv(t)
	for _, row := range []any{
		&model.WorkspaceGitSync{ID: 77, UserID: skOther, WorkspaceID: skForgn, Provider: "github", Repo: "o/r", Branch: "agentrq", LastError: "rate limited"},
		&model.TeamWorkspaceGitSync{ID: 78, TeamID: 1, TeamWorkspaceID: 5, UserID: skUser, Provider: "github", Repo: "o/t", Branch: "agentrq", LastError: "boom"},
	} {
		if err := e.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithCancel(e.ctx)
	t.Cleanup(stop)
	node := func() (Controller, *fakeFQ) {
		q := &fakeFQ{}
		return New(Params{Repository: e.c.repository, GitSync: e.pusher, GitQueue: q, GitSyncRetryOnJoin: true, GitSyncAddOns: e.teamGitSync()}), q
	}
	a, qa := node()
	b, qb := node()

	// Before the workers start, a join queues nothing.
	if queued, err := a.GitSyncJoined(ctx, skOther); queued || err != nil {
		t.Fatalf("a join before the start: %v, %v", queued, err)
	}
	for _, n := range []Controller{a, b} {
		if err := n.StartGitSync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(qa.queued())+len(qb.queued()) != 0 {
		t.Fatalf("queued at start: %v and %v", qa.queued(), qb.queued())
	}
	// The proxy routes skOther to a and skUser, by a team workspace, to b;
	// an account with no failed sync is left alone.
	for _, join := range []struct {
		n       Controller
		account int64
		want    bool
	}{{a, skOther, true}, {b, skUser, true}, {a, skUser + 1000, false}} {
		if queued, err := join.n.GitSyncJoined(ctx, join.account); queued != join.want || err != nil {
			t.Errorf("join of %d: %v, %v; want %v", join.account, queued, err, join.want)
		}
	}
	if got := append(qa.queued(), qb.queued()...); !slices.Equal(got, []int64{skOther, skUser}) {
		t.Fatalf("queued after the joins: a %v, b %v", qa.queued(), qb.queued())
	}

	// An account routed back here later is not checked again, as the boot
	// retry runs once a process: still failing, it is not queued twice.
	if queued, err := a.GitSyncJoined(ctx, skOther); queued || err != nil {
		t.Fatalf("a re-join: %v, %v", queued, err)
	}
	if got := qa.queued(); !slices.Equal(got, []int64{skOther}) {
		t.Fatalf("queued after a re-join: %v", got)
	}

	// A read that fails queues nothing, and says so; the next join reads
	// again.
	failTeamSQL(e.db, "query", "FROM `addon_teams_workspace_git_syncs`", 0)
	if queued, err := b.GitSyncJoined(ctx, skUser+1000); queued || err == nil {
		t.Fatalf("a failed read: %v, %v", queued, err)
	}
	if err := e.db.Create(&model.WorkspaceGitSync{ID: 79, UserID: skUser + 1000, WorkspaceID: skForgn + 1, Provider: "github", Repo: "o/s", Branch: "agentrq", LastError: "boom"}).Error; err != nil {
		t.Fatal(err)
	}
	if queued, err := b.GitSyncJoined(ctx, skUser+1000); !queued || err != nil {
		t.Fatalf("a join after a failed read: %v, %v", queued, err)
	}
}

// An add-on's skills with their own files are pushed under their folders,
// listed as its; with no add-on, a push names no contributor, so what one
// gave before is carried over.
func TestGitSync_AnAddOnsSkills(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	at := time.Unix(1700000000, 0)
	var reads int
	e.c.gitSyncAddOns = gitSyncAddOns([]GitSyncAddOn{{Name: "kit", GitSync: &addon.GitSync{
		Skills: func(_ context.Context, userID, workspaceID int64) ([]addon.GitSkill, error) {
			if userID != skUser || workspaceID != skWS {
				t.Errorf("skills of %d in %d", userID, workspaceID)
			}
			return []addon.GitSkill{{Folder: "kit", Name: "lint", ID: 1, UpdatedAt: at, FileCount: 1, TotalBytes: 4, Files: func(context.Context) ([]addon.SkillFile, error) {
				reads++
				return []addon.SkillFile{{Path: "SKILL.md", Content: []byte("lint")}, {Path: "../out", Content: []byte("no")}}, nil
			}}}, nil
		},
	}}})
	e.saveGitHub(t)
	snap := e.pusher.snap
	if string(snap.Files[".agentrq/skills/kit/lint/SKILL.md"]) != "lint" || !slices.Contains(snap.Skills, gitsync.Entry{ID: "lint", Path: ".agentrq/skills/kit/lint", By: "kit"}) || !slices.Equal(snap.Contributors, []string{"kit"}) || reads != 1 {
		t.Fatalf("snapshot %v %+v %v, %d reads", keys(snap.Files), snap.Skills, snap.Contributors, reads)
	}
	for p := range snap.Files {
		if strings.Contains(p, "out") {
			t.Fatalf("a path outside the skill was pushed: %s", p)
		}
	}
	// Unchanged, the add-on's files are not read again.
	e.c.GitSyncChanged(e.ctx, skUser)
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || reads != 1 {
		t.Fatalf("a push with nothing changed: %v, %d reads", err, reads)
	}

	e.c.gitSyncAddOns = nil
	e.remember(t, "new.md", "changed", 0)
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
		t.Fatal(err)
	}
	if snap := e.pusher.snap; len(snap.Contributors) != 0 || snap.Files[".agentrq/skills/kit/lint/SKILL.md"] != nil {
		t.Fatalf("with no add-on: %v %v", keys(snap.Files), snap.Contributors)
	}
}
