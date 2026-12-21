// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/binary"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/fq"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/addons/teams/teamparts"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/githubapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitlabapp"
	"github.com/agentrq/agentrq/backend/internal/service/gitsync"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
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

// gitEvents records the git sync events the server publishes, and the
// counts of the Teams add-on, by name, and each push's outcome.
type gitEvents struct {
	pubsub.Service
	mu       sync.Mutex
	actions  []string
	outcomes []string
}

func (p *gitEvents) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if e, ok := req.Event.(entity.CRUDEvent); ok {
		p.actions = append(p.actions, e.Action.String())
		if e.Action == entity.ActionGitSyncPush {
			p.outcomes = append(p.outcomes, e.SubAction)
		}
	}
	return &pubsub.PublishResponse{}, nil
}

// count records a count of the Teams add-on, and a push's outcome.
func (p *gitEvents) count(_ context.Context, c addon.Count) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.actions = append(p.actions, c.Action)
	if c.Action == teamentity.CountTeamGitSyncPush {
		p.outcomes = append(p.outcomes, c.Outcome)
	}
}

// last is the last two actions.
func (p *gitEvents) last() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.actions) < 2 {
		return slices.Clone(p.actions)
	}
	return slices.Clone(p.actions[len(p.actions)-2:])
}

// pushOutcomes are the outcomes the pushes so far were counted under.
func (p *gitEvents) pushOutcomes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.outcomes)
}

// fakeGitHubApp is a configured GitHub App: a state is "state-<user>", and
// tokens are minted per installation as tokens says.
type fakeGitHubApp struct {
	off           bool
	installations []githubapp.Installation
	listErr       error
	stateErr      error
	urlErr        error
	tokens        map[int64]error
	minted        []string
	// repos are each installation's repositories; tokens fails a listing too.
	repos map[int64][]string
}

func (f *fakeGitHubApp) Enabled() bool { return !f.off }
func (f *fakeGitHubApp) InstallURL(_ context.Context, state string) (string, error) {
	return "https://github.com/apps/x/installations/new?state=" + state, f.urlErr
}
func (f *fakeGitHubApp) NewState(_ context.Context, userID int64) (string, error) {
	return fmt.Sprintf("state-%d", userID), f.stateErr
}
func (f *fakeGitHubApp) CheckState(_ context.Context, state string, userID int64) error {
	if state != fmt.Sprintf("state-%d", userID) {
		return githubapp.ErrInvalidState
	}
	return nil
}
func (f *fakeGitHubApp) UserInstallations(_ context.Context, code string) ([]githubapp.Installation, error) {
	return f.installations, f.listErr
}
func (f *fakeGitHubApp) RepoToken(_ context.Context, id int64, repo string) (string, error) {
	f.minted = append(f.minted, fmt.Sprintf("%d/%s", id, repo))
	if err := f.tokens[id]; err != nil {
		return "", err
	}
	return fmt.Sprintf("tok-%d-%s", id, repo), nil
}
func (f *fakeGitHubApp) RepoWriteToken(_ context.Context, id int64, repo string) (string, error) {
	f.minted = append(f.minted, fmt.Sprintf("write %d/%s", id, repo))
	if err := f.tokens[id]; err != nil {
		return "", err
	}
	return fmt.Sprintf("wtok-%d-%s", id, repo), nil
}

func (f *fakeGitHubApp) Repositories(_ context.Context, id int64) ([]string, error) {
	if err := f.tokens[id]; err != nil {
		return nil, err
	}
	return f.repos[id], nil
}

// fakeGitLabApp is a configured GitLab application on gitlab.example: a
// state is "state-<user>", and each grant is numbered.
type fakeGitLabApp struct {
	off         bool
	host        string
	stateErr    error
	urlErr      error
	writeURLErr error
	// scope is what each grant is given.
	scope       string
	exchangeErr error
	userErr     error
	refreshErr  error
	revokeErr   error
	// onRefresh runs before a refresh answers, as another import might.
	onRefresh func()
	grants    int
	refreshed []string
	revoked   []string
	// projects are what Projects lists, or projectsErr.
	projects    []string
	projectsErr error
}

func (f *fakeGitLabApp) Enabled() bool { return !f.off }
func (f *fakeGitLabApp) Host() string {
	if f.host == "" {
		return "gitlab.example"
	}
	return f.host
}
func (f *fakeGitLabApp) AuthorizeURL(_ context.Context, state string) (string, error) {
	return "https://gitlab.example/oauth/authorize?state=" + state, f.urlErr
}
func (f *fakeGitLabApp) AuthorizeWriteURL(_ context.Context, state string) (string, error) {
	return "https://gitlab.example/oauth/authorize?scope=api&state=" + state, f.writeURLErr
}
func (f *fakeGitLabApp) NewState(_ context.Context, userID int64) (string, error) {
	return fmt.Sprintf("state-%d", userID), f.stateErr
}
func (f *fakeGitLabApp) CheckState(_ context.Context, state string, userID int64) error {
	if state != fmt.Sprintf("state-%d", userID) {
		return gitlabapp.ErrInvalidState
	}
	return nil
}
func (f *fakeGitLabApp) grant(life time.Duration) gitlabapp.Token {
	f.grants++
	return gitlabapp.Token{Access: fmt.Sprintf("a%d", f.grants), Refresh: fmt.Sprintf("r%d", f.grants), Expiry: time.Now().Add(life), Scope: f.scope}
}
func (f *fakeGitLabApp) Exchange(_ context.Context, code string) (gitlabapp.Token, error) {
	if f.exchangeErr != nil {
		return gitlabapp.Token{}, f.exchangeErr
	}
	return f.grant(2 * time.Hour), nil
}
func (f *fakeGitLabApp) Refresh(_ context.Context, refresh string) (gitlabapp.Token, error) {
	f.refreshed = append(f.refreshed, refresh)
	if f.onRefresh != nil {
		f.onRefresh()
	}
	if f.refreshErr != nil {
		return gitlabapp.Token{}, f.refreshErr
	}
	return f.grant(2 * time.Hour), nil
}
func (f *fakeGitLabApp) Username(_ context.Context, access string) (string, error) {
	return "ann", f.userErr
}
func (f *fakeGitLabApp) Projects(_ context.Context, access string) ([]string, error) {
	if f.projectsErr != nil {
		return nil, f.projectsErr
	}
	return f.projects, nil
}
func (f *fakeGitLabApp) Revoke(_ context.Context, token string) error {
	f.revoked = append(f.revoked, token)
	return f.revokeErr
}

// heldQueue is the server's queue of the accounts to push, which hands an
// account to its workers only once the test releases it: the pushes a
// write queues wait for the test, as the ones it makes itself do.
type heldQueue struct {
	fq.FileQueue
	mu      sync.Mutex
	waiting []int64
	ready   []int64
}

func (q *heldQueue) Push(_ context.Context, _ uint8, data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if id := int64(binary.BigEndian.Uint64(data)); !slices.Contains(q.waiting, id) {
		q.waiting = append(q.waiting, id)
	}
	return nil
}

func (q *heldQueue) Pop(context.Context, uint8) ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.ready) == 0 {
		return nil, fq.ErrEmpty
	}
	id := q.ready[0]
	q.ready = q.ready[1:]
	return binary.BigEndian.AppendUint64(nil, uint64(id)), nil
}

// release hands a queued account to the workers.
func (q *heldQueue) release(id int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.Index(q.waiting, id)
	if i < 0 {
		return false
	}
	q.waiting = slices.Delete(q.waiting, i, i+1)
	q.ready = append(q.ready, id)
	return true
}

// teamsGitName is the name the env's Teams add-on takes part in Git Sync
// under.
const teamsGitName = "addon_teams_teams"

// lastPart is the name of the add-on the env registers after the Teams
// add-on, whose targets are read last in a push of an account: when it
// is read, the account's pushes are done.
const lastPart = "test_pushes_done"

// handled is a push of an account done, or failed with err.
type handled struct {
	user int64
	err  error
}

type gitSyncEnv struct {
	*teamSkillEnv
	pusher *fakePusher
	github *fakeGitHubApp
	gitlab *fakeGitLabApp
	events *gitEvents
	queue  *heldQueue
	done   chan handled
	// tg is the Teams add-on's team workspace git sync, over the server's
	// adapters as the server wires it.
	tg teamgit.Controller
}

// newGitSyncEnv is the team skill fixture with the server's Git Sync on,
// the Teams add-on taking part as the server wires it with Teams on, and
// its workers started.
func newGitSyncEnv(t *testing.T) *gitSyncEnv {
	t.Helper()
	g := &gitSyncEnv{
		pusher: &fakePusher{res: gitsync.Result{Changed: true, Commit: "c1", URL: "https://example/c1"}},
		github: &fakeGitHubApp{tokens: map[int64]error{}},
		gitlab: &fakeGitLabApp{scope: "api"},
		events: &gitEvents{},
		queue:  &heldQueue{},
		done:   make(chan handled, 16),
	}
	newTeamSkillEnv(t, func(e *teamSkillEnv) {
		g.teamSkillEnv = e
		p := &e.params
		p.GitHubApp, p.GitLabApp, p.TokenKey, p.GitSync, p.GitQueue, p.PubSub = g.github, g.gitlab, testTokenKey, g.pusher, g.queue, g.events
		p.GitSyncAddOns = g.parts()
		// The teammates' memory, as Teams' parts give it, and the add-on
		// the server's content before add-ons took part is, as app wires them.
		p.MemoryPeers = memoryPeers(teamparts.Parts(teamStore(sqliteConn{e.db})).WorkspaceMemory)
		p.MemoryPeersBy, p.GitSyncLegacyBy = teamsGitName, teamsFiles.Name
	})
	g.tg = teamGit(g.teamSkillEnv, g.events.count)
	ctx, stop := context.WithCancel(g.ctx)
	t.Cleanup(stop)
	if err := g.c.StartGitSync(ctx); err != nil {
		t.Fatal(err)
	}
	return g
}

// parts are the add-ons' parts in Git Sync: the Teams add-on's, as the
// server wires it with Teams on, which tells when reading its own fails,
// and the last one's, which tells when the pushes are done.
func (e *gitSyncEnv) parts() []crud.GitSyncAddOn {
	teams := *teamGitSync(e.teamSkillEnv, e.events.count)
	workspaces, targets := teams.Workspaces, teams.Targets
	teams.Workspaces = func(ctx context.Context, userID int64) ([]int64, error) {
		ids, err := workspaces(ctx, userID)
		if err != nil {
			e.done <- handled{userID, err}
		}
		return ids, err
	}
	teams.Targets = func(ctx context.Context, userID int64) ([]addon.GitTarget, error) {
		ts, err := targets(ctx, userID)
		if err != nil {
			e.done <- handled{userID, err}
		}
		return ts, err
	}
	last := &addon.GitSync{Targets: func(_ context.Context, userID int64) ([]addon.GitTarget, error) {
		e.done <- handled{user: userID}
		return nil, nil
	}}
	return []crud.GitSyncAddOn{{Name: teamsGitName, GitSync: &teams}, {Name: lastPart, GitSync: last}}
}

// handle pushes what the account's changes reach, as a queued change of
// theirs does, and answers once the pushes are done.
func (e *gitSyncEnv) handle(t *testing.T, user int64) error {
	t.Helper()
	e.c.GitSyncChanged(e.ctx, user)
	if !e.queue.release(user) {
		t.Fatalf("%d is not queued", user)
	}
	select {
	case h := <-e.done:
		if h.user != user {
			t.Fatalf("pushed %d, want %d", h.user, user)
		}
		return h.err
	case <-time.After(30 * time.Second):
		t.Fatalf("the push of %d never ended", user)
		return nil
	}
}

func (e *gitSyncEnv) install(t *testing.T, account string, id int64) {
	t.Helper()
	if err := e.params.Repository.ReplaceGitHubInstallations(e.ctx, skUser, []model.GitHubInstallation{{ID: id, UserID: skUser, InstallationID: id, Account: account}}); err != nil {
		t.Fatal(err)
	}
}

func (e *gitSyncEnv) syncReq() entity.GitSyncRequest {
	return entity.GitSyncRequest{WorkspaceID: skWS, UserID: skUserStr}
}

// saveGitHub saves alpha's sync, then makes the push the save queues.
func (e *gitSyncEnv) saveGitHub(t *testing.T) *entity.GitSyncResponse {
	t.Helper()
	if _, err := e.c.SaveGitSync(e.ctx, entity.SaveGitSyncRequest{WorkspaceID: skWS, UserID: skUserStr, Provider: "github", Repo: " acme/notes.git "}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := e.handle(t, skUser); err != nil {
		t.Fatalf("push: %v", err)
	}
	rs, err := e.c.GetGitSync(e.ctx, e.syncReq())
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// contributors are the add-ons a push lists, but the env's own last one.
func contributors(snap gitsync.Snapshot) []string {
	return slices.DeleteFunc(slices.Clone(snap.Contributors), func(s string) bool { return s == lastPart })
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
