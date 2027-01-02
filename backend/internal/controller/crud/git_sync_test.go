// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/fq"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// fakePusher records each push, and answers as res and err say.
type fakePusher struct {
	mu     sync.Mutex
	pushes []gitsync.Target
	files  map[string][]byte
	snap   gitsync.Snapshot
	snaps  []gitsync.Snapshot
	// message is the last push's commit message.
	message string
	res     gitsync.Result
	err     error
	// during runs while a push is under way.
	during func()
}

func (f *fakePusher) Push(_ context.Context, t gitsync.Target, snap gitsync.Snapshot, message string) (gitsync.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, t)
	f.files, f.snap, f.message = snap.Files, snap, message
	f.snaps = append(f.snaps, snap)
	if f.during != nil {
		f.during()
	}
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
		if e.Action == entity.ActionGitSyncPush {
			p.outcomes = append(p.outcomes, e.SubAction)
		}
	}
	return &pubsub.PublishResponse{}, nil
}

// pushOutcomes are the outcomes the pushes so far were counted under.
func (p *gitEvents) pushOutcomes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.outcomes)
}

type gitSyncEnv struct {
	*skillEnv
	pusher *fakePusher
	github *fakeGitHubApp
	gitlab *fakeGitLabApp
	events *gitEvents
	// group is the add-on that takes part in Git Sync.
	group *groupGitSync
}

func newGitSyncEnv(t *testing.T) *gitSyncEnv {
	t.Helper()
	e := newSkillEnv(t)
	if err := e.db.AutoMigrate(&model.Memory{}, &model.WorkspaceGitSync{}); err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHubApp{tokens: map[int64]error{}}
	gl := &fakeGitLabApp{scope: "api"}
	p := &fakePusher{res: gitsync.Result{Changed: true, Commit: "c1", URL: "https://example/c1"}}
	ev := &gitEvents{}
	e.c.githubApp, e.c.gitlabApp, e.c.tokenKey, e.c.gitSync, e.c.pubsub = gh, gl, testTokenKey, p, ev
	g := &gitSyncEnv{skillEnv: e, pusher: p, github: gh, gitlab: gl, events: ev, group: newGroupGitSync()}
	e.c.gitSyncAddOns = gitSyncAddOns(g.groupPart())
	return g
}

// groupPart is the group add-on's part in Git Sync, as the server takes it.
func (e *gitSyncEnv) groupPart() []GitSyncAddOn {
	return []GitSyncAddOn{{Name: "group", GitSync: e.group.part()}}
}

// groupGitSync is an add-on's part in Git Sync as a group's is: the
// workspaces a member's change reaches, the skills it gives a workspace's
// push, and syncs of its own, which record how their pushes went. A read
// fails with what failing holds for it: "workspaces", "skills",
// "targets", "snapshot", "record" or "failed".
type groupGitSync struct {
	mu sync.Mutex
	// reached are the workspaces each account's change reaches.
	reached map[int64][]int64
	// skills are what each workspace's push is given.
	skills map[int64][]addon.GitSkill
	// targets are its own syncs; reach the accounts whose change pushes
	// each, by its ID, and targetSkills what each pushes.
	targets      []addon.GitTarget
	reach        map[int64][]int64
	targetSkills map[int64][]addon.GitSkill
	// failed are the accounts one of whose syncs' last push failed.
	failed  []int64
	pushed  []string
	failing map[string]error
}

func newGroupGitSync() *groupGitSync {
	return &groupGitSync{reached: map[int64][]int64{}, skills: map[int64][]addon.GitSkill{}, reach: map[int64][]int64{},
		targetSkills: map[int64][]addon.GitSkill{}, failing: map[string]error{}}
}

// fail makes the reads of what fail with err; nil makes them work again.
func (g *groupGitSync) fail(what string, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failing[what] = err
}

// target is the group's sync of that ID as it stands.
func (g *groupGitSync) target(id int64) addon.GitTarget {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, t := range g.targets {
		if t.ID == id {
			return t
		}
	}
	return addon.GitTarget{}
}

// pushes are the outcomes the group's own pushes were counted under.
func (g *groupGitSync) pushes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.pushed)
}

func (g *groupGitSync) part() *addon.GitSync {
	return &addon.GitSync{
		Workspaces: func(_ context.Context, userID int64) ([]int64, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return g.reached[userID], g.failing["workspaces"]
		},
		Skills: func(_ context.Context, _, workspaceID int64) ([]addon.GitSkill, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return g.skills[workspaceID], g.failing["skills"]
		},
		Targets: func(_ context.Context, userID int64) ([]addon.GitTarget, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			var out []addon.GitTarget
			for _, t := range g.targets {
				if slices.Contains(g.reach[t.ID], userID) {
					out = append(out, t)
				}
			}
			return out, g.failing["targets"]
		},
		Snapshot: func(_ context.Context, t addon.GitTarget) ([]addon.GitSkill, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return g.targetSkills[t.ID], g.failing["snapshot"]
		},
		Record: func(_ context.Context, t addon.GitTarget) error {
			g.mu.Lock()
			defer g.mu.Unlock()
			if err := g.failing["record"]; err != nil {
				return err
			}
			for i := range g.targets {
				if g.targets[i].ID == t.ID {
					g.targets[i] = t
				}
			}
			return nil
		},
		Pushed: func(_ context.Context, _ addon.GitTarget, outcome string) {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.pushed = append(g.pushed, outcome)
		},
		Failed: func(context.Context) ([]int64, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return slices.Clone(g.failed), g.failing["failed"]
		},
		HasFailed: func(_ context.Context, userID int64) (bool, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			return slices.Contains(g.failed, userID), g.failing["failed"]
		},
	}
}

// groupSkill is a skill of the group's, under its folder, with one file
// that names both.
func groupSkill(folder, name string, id int64, at time.Time) addon.GitSkill {
	body := md(name, "About "+name+" in "+folder+".")
	return addon.GitSkill{Folder: folder, Name: name, ID: id, UpdatedAt: at, FileCount: 1, TotalBytes: len(body),
		Files: func(context.Context) ([]addon.SkillFile, error) {
			return []addon.SkillFile{{Path: "SKILL.md", Content: []byte(body)}}, nil
		}}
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
	at := time.Unix(1700000000, 0)
	e.group.skills[skWS] = []addon.GitSkill{groupSkill("g1", "team-only", 1, at), groupSkill("g1", "deploy-team", 2, at)}
	e.group.skills[skWS2] = []addon.GitSkill{groupSkill("g1", "not-on-here", 3, at)}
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
	mine, team := ".agentrq/skills/"+monoflake.ID(skUser).String(), ".agentrq/skills/g1"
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
	// The add-on's skill is listed as its part, which is on.
	if !slices.Contains(snap.Skills, gitsync.Entry{ID: "team-only", Path: team + "/team-only", By: "group"}) || !slices.Equal(snap.Contributors, []string{"group"}) {
		t.Fatalf("the add-on's skill and contributors: %+v, %v", snap.Skills, snap.Contributors)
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
// reads, under their own id, and a teammate's change the add-on says
// reaches it pushes it.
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
	e.c.memoryPeersBy, e.c.gitLegacyBy = "group", "group"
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
	// Every memory but the workspace's own is the add-on's, which gave the
	// peers; the owner's skills and the workspace's memory are the sync's
	// own folders.
	for _, m := range e.pusher.snap.Memory {
		if want := map[bool]string{true: "", false: "group"}[strings.HasPrefix(m.Path, mine+"/")]; m.By != want {
			t.Errorf("%s is listed by %q, want %q", m.Path, m.By, want)
		}
	}
	if snap := e.pusher.snap; len(snap.Memory) != 4 || snap.Legacy != "group" ||
		!slices.Equal(snap.Own, []string{".agentrq/skills/" + monoflake.ID(skUser).String(), mine}) {
		t.Fatalf("memory %+v, own %v, legacy %q", snap.Memory, snap.Own, snap.Legacy)
	}
	// What was pushed for the account it was in before is the sync's own too, and
	// so goes, rather than being taken for an add-on's.
	moved, _, err := e.c.gitSnapshot(e.ctx, model.WorkspaceGitSync{UserID: skUser, WorkspaceID: skWS, FormerUserID: 4}, func(string) bool { return false })
	if err != nil || !slices.Equal(moved.Own[2:], []string{".agentrq/skills/" + monoflake.ID(4).String(), at(4, skWS)}) {
		t.Errorf("once it has moved its own folders are %v: %v", moved.Own, err)
	}

	// The teammate's memory changes: their queued change pushes the sync,
	// which the add-on says their change reaches.
	e.group.reached[skOther] = []int64{skWS, skForgn, skWS2}
	if _, err := e.c.repository.SaveMemory(e.ctx, model.Memory{ID: 901, UserID: skOther, WorkspaceID: skForgn, Name: "memory.md", Content: "theirs v2", Version: 1}); err != nil {
		t.Fatal(err)
	}
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 || string(e.pusher.files[theirs+"/memory.md"]) != "theirs v2" {
		t.Fatalf("a teammate's change: %v, %d pushes", err, e.pusher.count())
	}

	// The add-on off, the push holds the workspace's own memory alone, and
	// still names the own folders and the add-on the legacy entries are:
	// the branch keeps what its last claim listed as the add-on's.
	e.c.memoryPeers = nil
	if rs, _ := e.pushNow(); rs.LastError != "" {
		t.Fatalf("with the add-on off: %+v", rs)
	}
	if snap := e.pusher.snap; len(snap.Memory) != 1 || snap.Memory[0].Path != mine+"/memory.md" || snap.Memory[0].By != "" ||
		snap.Legacy != "group" || len(snap.Own) != 2 {
		t.Fatalf("with the add-on off: memory %+v, own %v, legacy %q", snap.Memory, snap.Own, snap.Legacy)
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
	e.c.queue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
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
	failSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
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
	e.c.queue, e.c.gitSyncNotify = q, notify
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
	failSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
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
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(e.ctx)
	defer func() { cancel(); q.Close(e.ctx) }()
	e.c.queue, e.c.gitSyncNotify, e.c.gitSyncDelay = q, make(chan struct{}, 1), time.Millisecond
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
	e.c.queue = q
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

// The wait before a push ends early when the worker stops, and the account it
// had taken goes back into the queue for the next start.
func TestGitSync_HandleStopsWaitingWhenCancelled(t *testing.T) {
	e := newGitSyncEnv(t)
	q := &fakeFQ{}
	e.c.queue, e.c.gitSyncNotify, e.c.gitSyncDelay = q, make(chan struct{}, 1), time.Hour
	e.c.gitSyncStarted.Store(true)
	ctx, cancel := context.WithCancel(e.ctx)
	cancel()
	if err := e.c.handleGitSync(ctx, skUser); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(q.added, []int64{skUser}) || e.pusher.count() != 0 {
		t.Fatalf("queued %v after %d pushes", q.added, e.pusher.count())
	}
}

// A push cut short by a stop is no failure: nothing is recorded or counted as
// one, no other push starts, and the account goes back into the queue.
func TestGitSync_APushCutByAStopIsNotAFailure(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys."))
	e.saveGitHub(t)
	e.saveAndPush(t, entity.SaveGitSyncRequest{WorkspaceID: skWS2, UserID: skUserStr, Provider: "github", Repo: "acme/other.git"})
	q := &fakeFQ{}
	e.c.queue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
	e.c.gitSyncStarted.Store(true)
	e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Deploys again."))
	e.remember(t, "memory.md", "changed", 0)
	q.added = nil
	n, outcomes := e.pusher.count(), e.events.pushOutcomes()

	ctx, stop := context.WithCancel(e.ctx)
	e.pusher.during, e.pusher.err = stop, context.Canceled
	if err := e.c.handleGitSync(ctx, skUser); err != nil {
		t.Fatal(err)
	}
	if got := e.pusher.count() - n; got != 1 {
		t.Errorf("%d pushes after the stop, want the one under way", got)
	}
	if got := e.events.pushOutcomes(); !slices.Equal(got, outcomes) {
		t.Errorf("counted %v", got[len(outcomes):])
	}
	for _, ws := range []int64{skWS, skWS2} {
		row, err := e.c.repository.GetWorkspaceGitSync(e.ctx, skUser, ws)
		if err != nil || row.LastError != "" {
			t.Errorf("workspace %d: %q, %v", ws, row.LastError, err)
		}
	}
	if !slices.Equal(q.added, []int64{skUser}) {
		t.Errorf("queued again %v", q.added)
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
		{"an add-on's skills", "", ""},
		{"skill files", "query", "FROM `skill_files`"},
		{"installations", "query", "FROM `github_installations`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := setup(t)
			if tc.sql == "" {
				e.group.fail("skills", errors.New("injected failure"))
			} else {
				failSQL(e.db, tc.kind, tc.sql, 0)
			}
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
		failSQL(e.db, "query", "FROM `gitlab_connections`", 0)
		if got := lastError(t, e); !strings.Contains(got, "injected failure") {
			t.Fatalf("error %q", got)
		}
	})
	t.Run("reads and writes of the sync", func(t *testing.T) {
		e := setup(t)
		failSQL(e.db, "query", "FROM `workspace_git_syncs`", 0)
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
	} {
		if err := e.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// skUser's failed push is of one of the add-on's own syncs.
	e.group.failed = []int64{skUser}
	ctx, stop := context.WithCancel(e.ctx)
	t.Cleanup(stop)
	node := func() (Controller, *fakeFQ) {
		q := &fakeFQ{}
		return New(Params{Repository: e.c.repository, GitSync: e.pusher, Queue: q, GitSyncRetryOnJoin: true, GitSyncAddOns: e.groupPart()}), q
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
	// The proxy routes skOther to a and skUser, by the add-on's sync, to b;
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
	e.group.fail("failed", errors.New("injected failure"))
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

// groupTarget is the group's sync 1, of its scope 50, which skUser set and
// skOther's changes reach too, pushing its skill team-only.
func (e *gitSyncEnv) groupTarget() {
	g := e.group
	g.targets = []addon.GitTarget{{ID: 1, Group: 7, Scope: 50, UserID: skUser, Provider: "github", Repo: "acme/skills", Branch: "agentrq",
		ClaimID: "claim-50", Description: "Skills of a group.", Message: "Sync group skills"}}
	g.reach[1] = []int64{skUser, skOther}
	g.targetSkills[1] = []addon.GitSkill{groupSkill("g50", "team-only", 1, time.Unix(1700000000, 0))}
}

// An add-on's own sync pushes the skills it gives, under their folders, as
// the account that set it, with its claim and message, after a change of
// any account it says the sync reaches; nothing changed, it pushes
// nothing. Its pushes are recorded and counted as the add-on's, and a
// refusal pushes nothing and is what the sync reads.
func TestGitSync_AnAddOnsOwnSync(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.groupTarget()
	g := e.group

	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 1 {
		t.Fatalf("push: %v, %d pushes", err, e.pusher.count())
	}
	if got := e.pusher.pushes[0]; got.Repo != "acme/skills" || got.Branch != "agentrq" || got.Token != "wtok-9-skills" || e.pusher.message != "Sync group skills" {
		t.Fatalf("pushed to %+v with %q", got, e.pusher.message)
	}
	folder := ".agentrq/skills/g50"
	if files := e.pusher.files; len(files) != 1 || files[folder+"/team-only/SKILL.md"] == nil {
		t.Fatalf("files %v", keys(files))
	}
	if snap := e.pusher.snap; snap.ID != "claim-50" || len(snap.Skills) != 1 || len(snap.Memory) != 0 || !slices.Equal(snap.Contributors, []string{"group"}) {
		t.Fatalf("snapshot %+v", snap)
	}
	if got := g.target(1); got.LastCommit != "c1" || got.LastURL != "https://example/c1" || got.Digest == "" || got.LastError != "" || got.LastSyncedAt == nil {
		t.Fatalf("recorded %+v", got)
	}
	// Its pushes are the add-on's to count, not a workspace's.
	if !slices.Equal(g.pushes(), []string{addon.GitPushSuccess}) || len(e.events.pushOutcomes()) != 0 {
		t.Fatalf("counted %v, and as a workspace's %v", g.pushes(), e.events.pushOutcomes())
	}

	// Nothing changed: no push. A new skill, after another account's
	// change it reaches: pushed. An account it does not reach: no push.
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 1 {
		t.Fatalf("unchanged: %v, %d pushes", err, e.pusher.count())
	}
	g.mu.Lock()
	g.targetSkills[1] = append(g.targetSkills[1], groupSkill("g50", "second", 2, time.Unix(1700000000, 0)))
	g.mu.Unlock()
	if err := e.c.handleGitSync(e.ctx, skUser+1000); err != nil || e.pusher.count() != 1 {
		t.Fatalf("an account it does not reach: %v, %d pushes", err, e.pusher.count())
	}
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 || e.pusher.files[folder+"/second/SKILL.md"] == nil {
		t.Fatalf("another account's change: %v, %d pushes", err, e.pusher.count())
	}

	// Refused: nothing pushed, and the refusal is what it records.
	g.fail("snapshot", &addon.Refusal{Status: http.StatusConflict, Message: "the account that set this sync left"})
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != 2 {
		t.Fatalf("refused: %v, %d pushes", err, e.pusher.count())
	}
	if got := g.target(1); got.LastError != "the account that set this sync left" {
		t.Fatalf("after a refusal it records %+v", got)
	}
	if got := g.pushes(); !slices.Equal(got, []string{addon.GitPushSuccess, addon.GitPushSuccess, addon.GitPushFailed}) {
		t.Fatalf("counted %v", got)
	}
}

// Two syncs of an add-on, each with a skill of one name, pushing to one
// branch: each pushes its own folder, so neither overwrites the other's.
func TestGitSync_AnAddOnsSyncsShareABranch(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.groupTarget()
	g := e.group
	at := time.Unix(1700000000, 0)
	second := g.targets[0]
	second.ID, second.Scope, second.ClaimID = 2, 52, "claim-52"
	g.targets = append(g.targets, second)
	g.reach[2] = []int64{skUser}
	g.targetSkills[1] = []addon.GitSkill{groupSkill("g50", "deploy", 1, at)}
	g.targetSkills[2] = []addon.GitSkill{groupSkill("g52", "deploy", 2, at)}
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
	if !strings.Contains(string(pushed[".agentrq/skills/g50/deploy/SKILL.md"]), "in g50.") || !strings.Contains(string(pushed[".agentrq/skills/g52/deploy/SKILL.md"]), "in g52.") || len(pushed) != 2 {
		t.Fatalf("pushed %v", keys(pushed))
	}
}

func TestGitSync_AnAddOnsSyncFailures(t *testing.T) {
	setup := func(t *testing.T) *gitSyncEnv {
		e := newGitSyncEnv(t)
		e.install(t, "acme", 9)
		e.groupTarget()
		return e
	}
	for _, what := range []string{"workspaces", "targets"} {
		t.Run("its "+what+" unread", func(t *testing.T) {
			e := setup(t)
			e.group.fail(what, errors.New("injected failure"))
			if err := e.c.handleGitSync(e.ctx, skUser); err == nil || e.pusher.count() != 0 {
				t.Fatalf("a queued sync: %v, %d pushes", err, e.pusher.count())
			}
		})
	}
	t.Run("its skills unread", func(t *testing.T) {
		e := setup(t)
		e.group.fail("snapshot", errors.New("injected failure"))
		if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != 0 {
			t.Fatalf("a queued sync: %v, %d pushes", err, e.pusher.count())
		}
		if got := e.group.target(1); !strings.Contains(got.LastError, "injected failure") {
			t.Fatalf("it records %+v", got)
		}
	})
	t.Run("a push whose result cannot be stored still answers", func(t *testing.T) {
		e := setup(t)
		e.group.fail("record", errors.New("injected failure"))
		job := e.c.pushGitJob(e.ctx, addOnGitJob(e.c.gitSyncAddOns[0], e.group.target(1)))
		if job.LastCommit != "c1" || job.target.Scope != 50 || job.target.LastCommit != "c1" {
			t.Errorf("the push answered %+v", job)
		}
	})
}

// A target an add-on's sync is saved with is checked as a workspace's is,
// its refusal one the add-on passes on.
func TestAddOnGitTarget(t *testing.T) {
	if repo, branch, err := AddOnGitTarget("github", " acme/skills.git ", ""); err != nil || repo != "acme/skills" || branch != DefaultGitSyncBranch {
		t.Fatalf("a good target: %q %q %v", repo, branch, err)
	}
	var rf *addon.Refusal
	if _, _, err := AddOnGitTarget("svn", "a/b", ""); !errors.As(err, &rf) || rf.Status != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown host: %v", err)
	}
}

// failSQL makes the statements of kind ("query" or "row") whose SQL holds
// text fail, after letting the first skip of them through.
func failSQL(db *gorm.DB, kind, text string, skip int) {
	seen := 0
	fail := func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), text) {
			if seen++; seen > skip {
				_ = tx.AddError(errors.New("injected failure on " + text))
			}
		}
	}
	name := fmt.Sprintf("test:sql:%s:%s:%d", kind, text, time.Now().UnixNano())
	if kind == "row" {
		_ = db.Callback().Row().After("gorm:row").Register(name, fail)
		return
	}
	_ = db.Callback().Query().After("gorm:query").Register(name, fail)
}

// The accounts an add-on's syncs failed to push for are queued at start
// with the server's own, once each, and a join asks the add-ons that can
// tell; a failed read of them fails the start.
func TestGitSync_StartQueuesAnAddOnsFailedSyncs(t *testing.T) {
	e := newGitSyncEnv(t)
	if err := e.db.Create(&model.WorkspaceGitSync{ID: 77, UserID: skOther, WorkspaceID: skForgn, Provider: "github", Repo: "o/r", Branch: "agentrq", LastError: "rate limited"}).Error; err != nil {
		t.Fatal(err)
	}
	e.group.failed = []int64{skOther, skUser}
	// An add-on with no syncs of its own is passed over.
	e.c.gitSyncAddOns = gitSyncAddOns(append([]GitSyncAddOn{{Name: "kit", GitSync: &addon.GitSync{}}}, e.groupPart()...))
	q := &fakeFQ{}
	ctx, stop := context.WithCancel(e.ctx)
	t.Cleanup(stop)
	e.c.queue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
	if err := e.c.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := q.queued(); !slices.Equal(got, []int64{skUser, skOther}) {
		t.Fatalf("queued at start %v", got)
	}
	if queued, err := e.c.GitSyncJoined(ctx, skUser+1000); queued || err != nil {
		t.Fatalf("the join of an account with none: %v, %v", queued, err)
	}
	e.group.fail("failed", errors.New("injected failure"))
	if err := e.c.StartGitSync(ctx); err == nil {
		t.Fatal("an add-on's failed syncs unread")
	}
}

// An add-on that gives a workspace no skills is listed with its push all
// the same: its part is on.
func TestGitSync_AnAddOnWithNoSkills(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.c.gitSyncAddOns = gitSyncAddOns([]GitSyncAddOn{{Name: "quiet", GitSync: &addon.GitSync{}}})
	e.saveGitHub(t)
	if got := e.pusher.snap.Contributors; !slices.Equal(got, []string{"quiet"}) {
		t.Fatalf("contributors %v", got)
	}
}

// Nothing of a closed account is pushed. What waited is pushed once it is
// open, after another start of the server too.
func TestGitSync_AClosedAccountsPushWaits(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	e.remember(t, "memory.md", "changed", 0)
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(e.ctx)
	var closed atomic.Bool
	closed.Store(true)
	e.c.queue, e.c.gitSyncDelay = q, time.Millisecond
	e.c.closed = func(userID int64) bool { return closed.Load() && userID == skUser }
	e.c.gitSyncStarted.Store(true)

	// Saving the sync pushed once, while it was open.
	open := e.pusher.count()
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil || e.pusher.count() != open {
		t.Fatalf("closed: %d more pushes, %v", e.pusher.count()-open, err)
	}
	// Still closed, it goes on waiting, once.
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
		t.Fatal(err)
	}
	e.c.releaseGitSync(e.ctx)
	if _, err := q.Pop(e.ctx, gitSyncQueueID); !errors.Is(err, fq.ErrEmpty) {
		t.Fatalf("queued while closed: %v", err)
	}

	// The server starts again, and the account is open.
	e.c.gitSyncHeld.Clear()
	closed.Store(false)
	e.c.releaseGitSync(e.ctx)
	data, err := q.Pop(e.ctx, gitSyncQueueID)
	if err != nil || !bytes.Equal(data, account(skUser)) {
		t.Fatalf("open again: %v, %v", data, err)
	}
	if _, err := q.Pop(e.ctx, gitSyncQueueID); !errors.Is(err, fq.ErrEmpty) {
		t.Errorf("queued twice: %v", err)
	}
}

// A push another account's change asks for waits too: neither a workspace
// reached through an add-on nor the add-on's own target of a closed account is
// pushed.
func TestGitSync_AnothersPushOfAClosedAccountWaits(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	e.remember(t, "memory.md", "changed", 0)
	e.c.gitSyncAddOns = gitSyncAddOns([]GitSyncAddOn{{Name: "kit", GitSync: &addon.GitSync{
		Workspaces: func(context.Context, int64) ([]int64, error) { return []int64{skWS}, nil },
		Targets: func(context.Context, int64) ([]addon.GitTarget, error) {
			return []addon.GitTarget{{ID: 5, UserID: skUser}}, nil
		},
	}}})
	q := &fakeFQ{}
	e.c.queue = q
	e.c.closed = func(userID int64) bool { return userID == skUser }
	open := e.pusher.count()
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != open {
		t.Fatalf("%d pushes of a closed account's, %v", e.pusher.count()-open, err)
	}
	if got := q.queued(); !slices.Equal(got, []int64{skUser}) {
		t.Errorf("held %v", got)
	}

	// One that cannot be held is tried again at the next change.
	e.c.gitSyncHeld.Clear()
	q.pushErr = errors.New("disk full")
	if err := e.c.handleGitSync(e.ctx, skUser); err != nil {
		t.Fatal(err)
	}
	if _, held := e.c.gitSyncHeld.Load(heldGitSync{skUser, skUser}); held {
		t.Error("taken for held")
	}

	// A queue that cannot be read releases nothing, and one cut short is passed
	// over.
	q.pushErr, q.added = nil, nil
	q.pops = []fakePop{{data: []byte("bad")}, {err: errors.New("disk")}}
	e.c.releaseGitSync(e.ctx)
	if got := q.queued(); len(got) != 1 { // the round's marker alone
		t.Errorf("released %v", got)
	}
	// Nor is anything taken off a queue that cannot mark the round.
	q.pushErr, q.pops = errors.New("disk full"), []fakePop{{data: account(skUser)}}
	e.c.releaseGitSync(e.ctx)
	if len(q.pops) != 1 {
		t.Error("read with no marker")
	}
}

// The held pushes are looked at when Git Sync starts, on a server that closes
// accounts.
func TestGitSync_StartReleasesWhatWasHeld(t *testing.T) {
	e := newGitSyncEnv(t)
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(e.ctx)
	if err := q.Push(e.ctx, gitSyncHeldQueueID, append(account(skUser), account(skUser)...)); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(e.ctx)
	defer stop()
	// Still closed, so it stays where it is put back.
	var asked atomic.Int32
	e.c.queue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
	e.c.closed = func(int64) bool { asked.Add(1); return true }
	if err := e.c.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); asked.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("the held pushes were not looked at")
		}
	}
}

// A push put by as the server stops is still there after it.
func TestGitSync_AHoldOutlivesAStop(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(e.ctx)
	e.c.queue = q
	e.c.closed = func(int64) bool { return true }
	stopped, stop := context.WithCancel(e.ctx)
	stop()
	_ = e.c.handleGitSync(stopped, skUser)
	e.c.holdGitSync(stopped, skOther, skOther)
	for range 2 {
		if _, err := q.Pop(e.ctx, gitSyncHeldQueueID); err != nil {
			t.Fatalf("a held push was lost: %v", err)
		}
	}
}

// A closed account's change still pushes an open account's sync it reaches,
// and what waits for a closed owner is asked for again by whose change it was:
// only that lists an add-on's target.
func TestGitSync_AClosedAccountsChangeAndAnothersSync(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "acme", 9)
	e.saveGitHub(t)
	e.remember(t, "memory.md", "changed", 0)
	targets := 0
	e.c.gitSyncAddOns = gitSyncAddOns([]GitSyncAddOn{{Name: "kit", GitSync: &addon.GitSync{
		Workspaces: func(context.Context, int64) ([]int64, error) { return []int64{skWS}, nil },
		Targets: func(context.Context, int64) ([]addon.GitTarget, error) {
			targets++
			return nil, nil
		},
	}}})
	shut := skOther
	e.c.closed = func(userID int64) bool { return userID == shut }
	q := &fakeFQ{}
	e.c.queue = q
	open := e.pusher.count()
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil || e.pusher.count() != open+1 || targets != 1 {
		t.Fatalf("an open account's sync: %d pushes, %d listings, %v", e.pusher.count()-open, targets, err)
	}

	// skUser's waits, for a change of skOther's.
	shut = skUser
	real, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	defer real.Close(e.ctx)
	e.c.queue = real
	e.c.gitSyncStarted.Store(true)
	if err := e.c.handleGitSync(e.ctx, skOther); err != nil {
		t.Fatal(err)
	}
	shut = 0
	e.c.releaseGitSync(e.ctx)
	if data, err := real.Pop(e.ctx, gitSyncQueueID); err != nil || !bytes.Equal(data, account(skOther)) {
		t.Errorf("queued again: %v, %v", data, err)
	}
}

// Told to stop while it pushes an add-on's syncs, it starts no further one and
// counts none as failed.
func TestGitSync_AStopEndsAnAddOnsPushes(t *testing.T) {
	e := newGitSyncEnv(t)
	e.install(t, "Acme", 9)
	e.groupTarget()
	g := e.group
	second := g.targets[0]
	second.ID, second.Scope, second.ClaimID = 2, 52, "claim-52"
	g.targets = append(g.targets, second)
	g.reach[2] = []int64{skUser}
	g.targetSkills[2] = g.targetSkills[1]
	q := &fakeFQ{}
	e.c.queue, e.c.gitSyncNotify = q, make(chan struct{}, 1)
	e.c.gitSyncStarted.Store(true)

	ctx, stop := context.WithCancel(e.ctx)
	e.pusher.during, e.pusher.err = stop, context.Canceled
	if err := e.c.handleGitSync(ctx, skUser); err != nil {
		t.Fatal(err)
	}
	if e.pusher.count() != 1 || len(g.pushes()) != 0 || !slices.Equal(q.added, []int64{skUser}) {
		t.Errorf("%d pushes, counted %v, queued again %v", e.pusher.count(), g.pushes(), q.added)
	}
}

// dyingQueue dies as the second held push is taken off it, as a killed server.
type dyingQueue struct {
	fq.FileQueue
	popped int
}

func (q *dyingQueue) Pop(ctx context.Context, id uint8) ([]byte, error) {
	if id == gitSyncHeldQueueID {
		if q.popped++; q.popped == 2 {
			panic("killed")
		}
	}
	return q.FileQueue.Pop(ctx, id)
}

// A server killed as it looks at what waits loses none of it.
func TestGitSync_AKilledReleaseLosesNoHeldPush(t *testing.T) {
	e := newGitSyncEnv(t)
	q, err := fq.New(fq.Params{Path: t.TempDir(), Queues: Queues})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close(e.ctx)
	e.c.queue = q
	e.c.closed = func(int64) bool { return true }
	for _, owner := range []int64{skUser, skOther, 77} {
		e.c.holdGitSync(e.ctx, owner, owner)
	}
	e.c.queue = &dyingQueue{FileQueue: q}
	func() {
		defer func() { _ = recover() }()
		e.c.releaseGitSync(e.ctx)
	}()

	held := map[uint64]bool{}
	for {
		data, err := q.Pop(e.ctx, gitSyncHeldQueueID)
		if err != nil {
			break
		}
		if len(data) == 16 {
			held[binary.BigEndian.Uint64(data)] = true
		}
	}
	if len(held) != 3 {
		t.Errorf("%d of 3 held pushes are left", len(held))
	}
}
