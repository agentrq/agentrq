// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamlive"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamtest"
	"github.com/agentrq/agentrq/backend/audit"
)

// heard is what a test host was told: counts, Git Sync changes and mail.
type heard struct {
	mu     sync.Mutex
	counts []addon.Count
	synced []int64
	mailed []string
}

func (h *heard) count(_ context.Context, c addon.Count) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.counts = append(h.counts, c)
}

func (h *heard) gitSyncChanged(_ context.Context, userID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.synced = append(h.synced, userID)
}

func (h *heard) countsSoFar() []addon.Count {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.counts)
}

// originKey carries the Caller origin a test host reads.
type originKey struct{}

func withOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// testHostOf is a host on c and nothing else of use.
func testHostOf(c addon.Config) addon.Host {
	h, _ := testHost(nil, c)
	return h
}

// testHost is a host on db and c, reading the signed-in user from the
// X-User header, whose server's events never come and whose Count, Git Sync
// and mail it records.
func testHost(db *gorm.DB, c addon.Config) (addon.Host, *heard) {
	got := &heard{}
	var ids atomic.Int64
	ids.Store(1_000_000)
	return addon.Host{
		Config: c,
		DB:     func(context.Context) *gorm.DB { return db },
		NextID: func() int64 { return ids.Add(1) },
		Origin: "https://agentrq.example",
		UserID: func(c fiber.Ctx) string { return c.Get("X-User") },
		Request: func(fiber.Ctx) (context.Context, context.CancelFunc) {
			return context.WithCancel(context.Background())
		},
		Audit:        func(fiber.Ctx, audit.Action) *zerolog.Event { return nil },
		AuditRefused: func(fiber.Ctx, audit.Action, string) *zerolog.Event { return nil },
		SendFile:     func(fiber.Ctx, addon.File) error { return nil },
		Events: func(ctx context.Context) (<-chan addon.Event, error) {
			ch := make(chan addon.Event)
			go func() {
				<-ctx.Done()
				close(ch)
			}()
			return ch, nil
		},
		Mail: func(_ context.Context, to, _, _ string) error {
			got.mu.Lock()
			defer got.mu.Unlock()
			got.mailed = append(got.mailed, to)
			return nil
		},
		MailOn:            func() bool { return true },
		LockUser:          func(*gorm.DB, int64) error { return nil },
		WorkspaceIDResets: func(context.Context, time.Time) ([]addon.WorkspaceIDReset, error) { return nil, nil },
		GitSyncChanged:    got.gitSyncChanged,
		Count:             got.count,
		Caller: func(ctx context.Context) addon.Caller {
			origin, _ := ctx.Value(originKey{}).(string)
			return addon.Caller{Origin: origin}
		},
		Live:         func(int64, addon.LiveEvent) {},
		Listening:    func(int64) bool { return false },
		AnyListening: func() bool { return false },
	}, got
}

// teamDB is a database with the server's tables and Teams', as the server
// migrates them.
func teamDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "teams.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := teamtest.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// Teams registers itself from its init, off by default, with its tables,
// its hooks and its store kept like the server's skills.
func TestTeamsRegisters(t *testing.T) {
	i := slices.IndexFunc(addon.Registered(), func(a addon.AddOn) bool { return a.Name == "teams" })
	if i < 0 {
		t.Fatal("teams is not registered")
	}
	a := addon.Registered()[i]
	if a.Block != "teams" || a.FilesLike != "skills" || a.Check == nil || a.Build == nil {
		t.Errorf("registered as %+v", a)
	}
	if len(a.Models) != len(teammodel.Models()) || a.Hooks.WorkspaceDeleted == nil || a.Hooks.WorkspaceIDReset == nil || a.Hooks.PanoDocDeleted == nil {
		t.Errorf("%d models, hooks %+v", len(a.Models), a.Hooks)
	}
}

// Every team action is counted, under its name; a team workspace's push
// under its outcome too.
func TestTelemetry(t *testing.T) {
	got := telemetry()
	if len(got) != len(teamentity.Telemetry) {
		t.Fatalf("%d actions, want %d", len(got), len(teamentity.Telemetry))
	}
	for i, a := range got {
		if a.Name != teamentity.Telemetry[i] || a.NotStored {
			t.Errorf("action %d is %+v", i, a)
		}
		want := []string(nil)
		if a.Name == teamentity.CountTeamGitSyncPush {
			want = []string{addon.GitPushSuccess, addon.GitPushFailed}
		}
		if !slices.Equal(a.Outcomes, want) {
			t.Errorf("%s's outcomes are %v, want %v", a.Name, a.Outcomes, want)
		}
	}
}

// Built on a host, Teams serves its routes on it and gives the parts the
// server reads, and Built says so; a build that fails does not.
func TestBuild(t *testing.T) {
	db := teamDB(t)
	h, _ := testHost(db, yamlConfig{yaml: "teams:\n  enabled: true\n"})
	built.Store(false)
	if _, err := build(testHostOf(yamlConfig{err: errors.New("unreadable")})); err == nil || Built() {
		t.Fatalf("a build that failed = %v, Built %v", err, Built())
	}
	parts, err := build(h)
	if err != nil {
		t.Fatal(err)
	}
	if !Built() {
		t.Error("Teams built is not Built")
	}
	if parts.Routes == nil || parts.Start == nil || parts.Stop == nil || parts.ReservedSeats == nil || parts.ConsentLabels == nil ||
		parts.WorkspaceTexts == nil || parts.PanoAccess == nil || parts.WorkspaceMemory == nil || parts.WorkspaceSkills == nil ||
		parts.GitSync == nil || parts.GitSync.Pushed == nil {
		t.Fatalf("parts %+v", parts)
	}
	app := fiber.New()
	parts.Routes(app.Group("/api/v1"))
	alice := monoflake.ID(42).String()
	call := func(method, path, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-User", alice)
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := call("GET", "/api/v1/teams", ""); code != 200 || body != `{"teams":[]}` {
		t.Fatalf("GET /teams answered %d %s", code, body)
	}
	if code, body := call("POST", "/api/v1/teams", `{"name":"core"}`); code != 201 {
		t.Fatalf("POST /teams answered %d %s", code, body)
	}
	if code, body := call("GET", "/api/v1/teams", ""); code != 200 || !strings.Contains(body, `"name":"core"`) {
		t.Fatalf("GET /teams after a create answered %d %s", code, body)
	}
	// A workspace's team skills go through the built skill controller,
	// which resolves the workspace as the server's skill routes do.
	if _, err := parts.WorkspaceSkills.Search(context.Background(), "", 7, ""); !errors.Is(err, errInvalidRequest) {
		t.Errorf("searching the team skills of no one's workspace = %v, want %v", err, errInvalidRequest)
	}
}

// A built Teams runs the server's team hooks (Host.Hooks) for its changes,
// after the hooks added to its own list, in the change's transaction: a
// refusal from either list leaves the team as it was, and with both passing
// the team goes and each heard it.
func TestBuildRunsTheServersTeamHooks(t *testing.T) {
	added.mu.Lock()
	saved := added.all
	added.all = nil
	added.mu.Unlock()
	t.Cleanup(func() {
		added.mu.Lock()
		added.all = saved
		added.mu.Unlock()
		built.Store(false)
	})
	errRefused := errors.New("refused")
	var heard []string
	refuse := ""
	hook := func(name string) func(*gorm.DB, int64) error {
		return func(tx *gorm.DB, teamID int64) error {
			var n int64
			if err := tx.Model(&teammodel.Team{}).Where("id = ?", teamID).Count(&n).Error; err != nil || n != 1 {
				t.Errorf("%s ran outside the change, seeing %d teams (%v)", name, n, err)
			}
			heard = append(heard, name)
			if name == refuse {
				return errRefused
			}
			return nil
		}
	}
	AddHooks(Hooks{TeamDeleting: hook("added")})
	h, _ := testHost(teamDB(t), yamlConfig{yaml: "teams:\n  enabled: true\n"})
	h.Hooks = addon.Hooks{TeamDeleting: hook("server")}
	parts, err := build(h)
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	parts.Routes(app.Group("/api/v1"))
	call := func(method, path, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-User", monoflake.ID(42).String())
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	code, body := call("POST", "/api/v1/teams", `{"name":"core"}`)
	var team struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	if err := json.Unmarshal([]byte(body), &team); code != 201 || err != nil {
		t.Fatalf("POST /teams answered %d %s (%v)", code, body, err)
	}
	del := "/api/v1/teams/" + team.ID + "?version=" + strconv.FormatInt(team.Version, 10)
	for _, c := range []struct {
		refuse string
		heard  []string
	}{
		{"added", []string{"added"}},
		{"server", []string{"added", "server"}},
	} {
		refuse, heard = c.refuse, nil
		if code, body := call("DELETE", del, ""); code < 400 || !slices.Equal(heard, c.heard) {
			t.Errorf("%s refusing: DELETE answered %d %s, heard %q, want %q", c.refuse, code, body, heard, c.heard)
		}
		if _, body := call("GET", "/api/v1/teams", ""); !strings.Contains(body, `"name":"core"`) {
			t.Errorf("%s refusing deleted the team: %s", c.refuse, body)
		}
	}
	refuse, heard = "", nil
	if code, body := call("DELETE", del, ""); code >= 300 || !slices.Equal(heard, []string{"added", "server"}) {
		t.Errorf("DELETE answered %d %s, heard %q", code, body, heard)
	}
	if _, body := call("GET", "/api/v1/teams", ""); body != `{"teams":[]}` {
		t.Errorf("the team deleted is still listed: %s", body)
	}
}

// Invitations are mailed only when they go by email and the server sends
// email; otherwise the inviter is given the link.
func TestInvitationMail(t *testing.T) {
	h, got := testHost(nil, nil)
	for _, tc := range []struct {
		emailInvites, mailOn, mailed bool
	}{
		{true, true, true},
		{true, false, false},
		{false, true, false},
		{false, false, false},
	} {
		h.MailOn = func() bool { return tc.mailOn }
		mail := invitationMail(h, Config{EmailInvites: tc.emailInvites})
		if (mail != nil) != tc.mailed {
			t.Errorf("email invites %v, mail on %v: mail set is %v", tc.emailInvites, tc.mailOn, mail != nil)
		}
		if mail != nil {
			if err := mail(context.Background(), "new@example.com", "Join", "body"); err != nil || len(got.mailed) != 1 || got.mailed[0] != "new@example.com" {
				t.Errorf("mailed %v, %v", got.mailed, err)
			}
		}
	}
	h.MailOn = nil
	if invitationMail(h, Config{EmailInvites: true}) != nil {
		t.Error("a host that cannot say whether it mails mails")
	}
}

// A workspace request's skills are its owner's, and a fork's its parent's;
// another's workspace is not found, whatever the check answers.
func TestSkillOwner(t *testing.T) {
	ctx := context.Background()
	alice := monoflake.ID(42).String()
	unavailable := errors.New("database unavailable")
	workspaces := map[int64]addon.Workspace{
		7: {ID: 7, UserID: 42},
		8: {ID: 8, UserID: 42, ForkOfID: 7},
		9: {ID: 9, UserID: 43},
	}
	h := addon.Host{
		CanOpenWorkspace: func(_ context.Context, userID string, id int64) error {
			switch {
			case id == 99:
				return unavailable
			case userID != alice || workspaces[id].UserID != 42:
				return addon.ErrNotFound
			}
			return nil
		},
		Workspace: func(_ context.Context, id int64) (addon.Workspace, error) {
			if w, ok := workspaces[id]; ok {
				return w, nil
			}
			return addon.Workspace{}, addon.ErrNotFound
		},
	}
	owner := skillOwner(h)
	for _, tc := range []struct {
		workspace int64
		user      string
		uid, from int64
		err       error
	}{
		{7, alice, 42, 7, nil},
		{8, alice, 42, 7, nil},
		{9, alice, 0, 0, addon.ErrNotFound},
		{99, alice, 0, 0, unavailable},
		{0, alice, 0, 0, errInvalidRequest},
		{7, "", 0, 0, errInvalidRequest},
	} {
		uid, from, err := owner(ctx, tc.workspace, tc.user)
		if uid != tc.uid || from != tc.from || !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("workspace %d by %q: %d, %d, %v; want %d, %d, %v", tc.workspace, tc.user, uid, from, err, tc.uid, tc.from, tc.err)
		}
	}
	// The check passes, and the workspace is gone or another's by the read.
	h.CanOpenWorkspace = func(context.Context, string, int64) error { return nil }
	owner = skillOwner(h)
	for _, id := range []int64{9, 10} {
		if _, _, err := owner(ctx, id, alice); !errors.Is(err, addon.ErrNotFound) {
			t.Errorf("workspace %d read after the check: %v", id, err)
		}
	}
}

// A team skill change is counted by the person who made it, and told to
// the team's open pages; an agent's change, over MCP, only told. An action
// that is no team skill count is neither.
func TestSkillChanged(t *testing.T) {
	h, got := testHost(nil, nil)
	listed := make(chan int64, 4)
	store := liveStore{members: func(teamID int64) { listed <- teamID }}
	live := teamlive.Live{AnyListening: func() bool { return true }, Listening: func(int64) bool { return false }}
	changed := skillChanged(h, store, live)
	ctx := context.Background()
	changed(ctx, teamentity.CountTeamSkillCreate, 1, 2, 3, 4)
	changed(withOrigin(ctx, "mcp"), teamentity.CountTeamSkillDelete, 1, 2, 5, 4)
	changed(ctx, "no_such_action", 1, 2, 6, 4)
	want := []addon.Count{{Action: teamentity.CountTeamSkillCreate, UserID: 1, WorkspaceID: 2, Actor: "human"}}
	if c := got.countsSoFar(); !slices.Equal(c, want) {
		t.Errorf("counted %+v, want %+v", c, want)
	}
	told := []int64{<-listed, <-listed}
	slices.Sort(told)
	if !slices.Equal(told, []int64{3, 5}) {
		t.Errorf("told teams %v, want 3 and 5", told)
	}
	select {
	case id := <-listed:
		t.Errorf("told team %d of an action that is no team skill count", id)
	case <-time.After(50 * time.Millisecond):
	}
}

// A team workspace's push is counted by its member, as an agent, under its
// outcome; a failed one on Prometheus only.
func TestGitSyncPushed(t *testing.T) {
	h, got := testHost(nil, nil)
	pushed := gitSyncPushed(h)
	ctx := context.Background()
	pushed(ctx, 1, 9, addon.GitPushSuccess)
	pushed(ctx, 2, 9, addon.GitPushFailed)
	want := []addon.Count{
		{Action: teamentity.CountTeamGitSyncPush, UserID: 1, Actor: "agent", Outcome: addon.GitPushSuccess},
		{Action: teamentity.CountTeamGitSyncPush, UserID: 2, Actor: "agent", Outcome: addon.GitPushFailed, NotStored: true},
	}
	if c := got.countsSoFar(); !slices.Equal(c, want) {
		t.Errorf("counted %+v, want %+v", c, want)
	}
}

// A deleted workspace takes its team rows, and only its own; a reset moves
// them and the team log's targets; a deleted Pano doc takes its shares.
func TestHooks(t *testing.T) {
	db := teamDB(t)
	for _, row := range []any{
		&teammodel.WorkspaceShare{ID: 1, TeamID: 1, WorkspaceID: 100, UserID: 10},
		&teammodel.WorkspaceShare{ID: 2, TeamID: 1, WorkspaceID: 101, UserID: 10},
		&teammodel.MemoryExclusion{WorkspaceID: 100, UserID: 10, ExcludedUserID: 11},
		&teammodel.MemoryExclusion{WorkspaceID: 101, UserID: 10, ExcludedUserID: 11},
		&teammodel.TeamSkillChoice{ID: 1, SkillID: 5, WorkspaceID: 100, UserID: 10},
		&teammodel.TeamSkillChoice{ID: 2, SkillID: 5, WorkspaceID: 101, UserID: 10},
		&teammodel.TeamManagementActivity{ID: 1, TeamID: 1, Action: teammodel.TeamActivityWorkspaceShared, TargetWorkspaceID: ptr(int64(101)), Details: "{}"},
		&teammodel.PanoDocShare{ID: 1, DocID: 7, TeamID: 1, UserID: 10},
		&teammodel.PanoDocShare{ID: 2, DocID: 8, TeamID: 1, UserID: 10},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	hooks := AddOn.Hooks
	if err := db.Transaction(func(tx *gorm.DB) error { return hooks.WorkspaceDeleted(tx, 100) }); err != nil {
		t.Fatal(err)
	}
	if got := workspaceIDs(t, db); got != "101 101 101" {
		t.Errorf("after deleting 100, the shares, exclusions and choices are of %s", got)
	}
	for range 2 {
		if err := db.Transaction(func(tx *gorm.DB) error { return hooks.WorkspaceIDReset(tx, 10, 101, 102) }); err != nil {
			t.Fatal(err)
		}
	}
	if got := workspaceIDs(t, db); got != "102 102 102" {
		t.Errorf("after resetting 101 to 102, twice, they are of %s", got)
	}
	var act teammodel.TeamManagementActivity
	if err := db.First(&act, 1).Error; err != nil || act.TargetWorkspaceID == nil || *act.TargetWorkspaceID != 102 {
		t.Errorf("the team log targets %v (%v), want 102", act.TargetWorkspaceID, err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error { return hooks.PanoDocDeleted(tx, 7) }); err != nil {
		t.Fatal(err)
	}
	var docs []int64
	db.Model(&teammodel.PanoDocShare{}).Order("doc_id").Pluck("doc_id", &docs)
	if !slices.Equal(docs, []int64{8}) {
		t.Errorf("the shared docs are %v, want only 8", docs)
	}
}

func ptr[T any](v T) *T { return &v }

// workspaceIDs are the workspaces of the shares, the memory exclusions and
// the team skill choices, in that order.
func workspaceIDs(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var out []string
	for _, m := range []any{&teammodel.WorkspaceShare{}, &teammodel.MemoryExclusion{}, &teammodel.TeamSkillChoice{}} {
		var ids []int64
		if err := db.Model(m).Order("workspace_id").Pluck("workspace_id", &ids).Error; err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			out = append(out, strconv.FormatInt(id, 10))
		}
	}
	return strings.Join(out, " ")
}
