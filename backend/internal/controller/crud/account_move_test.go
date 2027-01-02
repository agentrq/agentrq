// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	movingFrom = int64(7001)
	movingTo   = int64(7002)
)

// endingConn is a machine whose agents end once it is told to stop them.
type endingConn struct {
	db     *gorm.DB
	deaf   bool
	mu     sync.Mutex
	kills  int
	closed bool
}

func (c *endingConn) Send(wire.Frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kills++
	if c.deaf {
		return nil
	}
	return c.db.Model(&model.Session{}).Where("1 = 1").UpdateColumn("status", "exited").Error
}

func (c *endingConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

type moveEnv struct {
	c      *controller
	db     *gorm.DB
	conn   *endingConn
	events *[]entity.CRUDEvent
}

// newMoveEnv is an account with an agent at work on a machine, and one it may
// be moved to.
func newMoveEnv(t *testing.T) *moveEnv {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "move.db")+"?_pragma=synchronous(0)&_pragma=busy_timeout(5000)"), &gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if conns, err := db.DB(); err == nil {
			_ = conns.Close()
		}
	})
	now := time.Now().UTC()
	if err := errors.Join(db.AutoMigrate(model.Migrated()...), (addontest.Accounts{}).Migrate(db),
		(addontest.Accounts{}).Create(db, addon.Account{ID: movingFrom, Email: "a@example.com"}),
		(addontest.Accounts{}).Create(db, addon.Account{ID: movingTo, Email: "b@example.com"}),
		db.Create(&model.Workspace{ID: 1, UserID: movingFrom, Name: "app"}).Error,
		db.Create(&model.Workspace{ID: 2, UserID: movingFrom, Name: model.SupervisorWorkspaceName}).Error,
		db.Create(&model.Workspace{ID: 3, UserID: movingTo, Name: model.SupervisorWorkspaceName, CreatedAt: now, UpdatedAt: now}).Error,
		db.Create(&model.Machine{ID: 4, UserID: movingFrom, Name: "laptop", Enabled: true, LastSeenAt: &now}).Error,
		db.Create(&model.Session{ID: 5, UserID: movingFrom, WorkspaceID: 1, MachineID: 4, Status: "running"}).Error,
	); err != nil {
		t.Fatal(err)
	}
	e := newMachineTelemetryEnv(t)
	c := e.controller.(*controller)
	c.repository = base.NewWithAccounts(gormConn{db: db}, func() addon.Accounts { return accounts.WithRoot(addontest.Accounts{}) })
	c.machines = machine.NewRegistry("here")
	c.detach = func(f func()) { f() }
	c.moveTimes = moveTimes{hold: time.Minute, stop: 100 * time.Millisecond, ask: 5 * time.Millisecond, follow: 10 * time.Millisecond}
	conn := &endingConn{db: db}
	c.machines.Add(4, conn)
	return &moveEnv{c: c, db: db, conn: conn, events: e.events}
}

func mayMove(*gorm.DB) error { return nil }

func unusedSupervisor(base.Tx, int64) (bool, error) { return false, nil }

func (e *moveEnv) move() error {
	req := entity.MoveAccountRequest{UserID: movingFrom, ToUserID: movingTo, SupervisorName: "supervisor (Acme)", By: "test"}
	var err error
	if req.Merges, err = e.c.AccountMerges(context.Background(), movingFrom, movingTo, nil); err != nil {
		return err
	}
	return e.c.MoveAccount(context.Background(), req, mayMove, MoveAsks{Used: unusedSupervisor})
}

func (e *moveEnv) state(t *testing.T) entity.AccountMove {
	t.Helper()
	m, err := e.c.AccountMove(context.Background(), movingFrom)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (e *moveEnv) workspaces(t *testing.T, userID int64) []int64 {
	t.Helper()
	var ids []int64
	if err := e.db.Model(&model.Workspace{}).Where("user_id = ?", userID).Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestMoveAccount_StopsTheAgentsThenMovesAll(t *testing.T) {
	e := newMoveEnv(t)
	gone := []int64{}
	e.c.machineGone = func(id int64) { gone = append(gone, id) }
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if e.conn.kills != 1 || !slices.Equal(gone, []int64{4}) {
		t.Errorf("the machine was told %d times to stop, and %v let go", e.conn.kills, gone)
	}
	if got := e.workspaces(t, movingTo); !slices.Equal(got, []int64{1, 2}) || len(e.workspaces(t, movingFrom)) != 0 {
		t.Errorf("the other account has %v, want both workspaces and not the supervisor nobody used", got)
	}
	told := map[int64][]entity.Action{}
	for _, ev := range *e.events {
		told[ev.UserID] = append(told[ev.UserID], ev.Action)
		if !ev.NotStored {
			t.Errorf("%+v is counted", ev)
		}
	}
	if len(told[movingFrom]) != 2 || len(told[movingTo]) != 3 || !slices.Contains(told[movingTo], entity.ActionWorkspaceDelete) {
		t.Errorf("told %v", told)
	}
	if got := e.state(t); got.State != entity.AccountMoveMoved || got.ToUserID != movingTo {
		t.Errorf("moved, it is %+v", got)
	}
	ctx, stop := context.WithCancel(context.Background())
	e.c.StartAccountMoves(ctx)
	for until := time.Now().Add(5 * time.Second); e.state(t).State != entity.AccountMoveNone && time.Now().Before(until); {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	e.c.WaitForWorkers()
	if got := e.state(t); got.State != entity.AccountMoveNone {
		t.Errorf("once all has followed it is %+v", got)
	}
}

// A used supervisor is merged into the one that moves.
func TestMoveAccount_MergesASupervisorThatWasUsed(t *testing.T) {
	e := newMoveEnv(t)
	links := &endedLinks{}
	e.c.slackLinks = links
	if err := errors.Join(e.db.Create(&model.Task{ID: 9, WorkspaceID: 3, UserID: movingTo, Title: "theirs"}).Error,
		e.db.Create(&model.SlackWorkspaceLink{WorkspaceID: 2, SlackChannelID: "C2"}).Error,
		e.db.Create(&model.SlackWorkspaceLink{WorkspaceID: 3, SlackChannelID: "C3"}).Error); err != nil {
		t.Fatal(err)
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	var task model.Task
	if err := e.db.Take(&task, 9).Error; err != nil || task.WorkspaceID != 2 {
		t.Errorf("its task is %+v: %v", task, err)
	}
	if !slices.Equal(links.replaced, []int64{3}) {
		t.Errorf("the Slack links of %v were ended, want only the one that lost its own", links.replaced)
	}
	if !slices.ContainsFunc(*e.events, func(ev entity.CRUDEvent) bool {
		return ev.Action == entity.ActionWorkspaceDelete && ev.WorkspaceID == 3 && ev.UserID == movingTo
	}) {
		t.Errorf("nobody was told that it is gone: %+v", *e.events)
	}
	// A link to the one that is gone leads to the other, and only a page asks so.
	get := func(userID int64, follow bool) (int64, error) {
		rs, err := e.c.GetWorkspace(context.Background(), entity.GetWorkspaceRequest{ID: 3, UserID: monoflake.ID(userID).String(), FollowMerge: follow})
		if err != nil {
			return 0, err
		}
		return rs.Workspace.ID, nil
	}
	if id, err := get(movingTo, true); err != nil || id != 2 {
		t.Errorf("its link leads to %d: %v", id, err)
	}
	for name, ask := range map[string]func() (int64, error){
		"somebody else's": func() (int64, error) { return get(movingFrom, true) },
		"no page":         func() (int64, error) { return get(movingTo, false) },
	} {
		if _, err := ask(); !errors.Is(err, base.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Nobody is asked about the agents of a workspace that takes no part.
func TestMoveAccount_StopsTheAgentsOfWhatItTakesIn(t *testing.T) {
	e := newMoveEnv(t)
	if err := errors.Join(
		e.db.Create(&model.Workspace{ID: 6, UserID: movingTo, Name: "app"}).Error,
		e.db.Create(&model.Workspace{ID: 8, UserID: movingTo, Name: "theirs", ForkOfID: 6}).Error,
		e.db.Create(&model.Session{ID: 7, UserID: movingTo, WorkspaceID: 6, MachineID: 4, Status: "running"}).Error,
	); err != nil {
		t.Fatal(err)
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if e.conn.kills == 0 || !slices.Equal(e.workspaces(t, movingTo), []int64{1, 2, 8}) {
		t.Errorf("told %d times to stop, and the workspaces are %v", e.conn.kills, e.workspaces(t, movingTo))
	}
	if !slices.ContainsFunc(*e.events, func(ev entity.CRUDEvent) bool { return ev.Action == entity.ActionWorkspaceMove && ev.WorkspaceID == 8 }) {
		t.Error("what serves the other's fork is not told of its new parent")
	}
}

func TestMoveAccount_MovesNothingWhenAnAgentDoesNotStop(t *testing.T) {
	e := newMoveEnv(t)
	e.conn.deaf = true
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	got := e.state(t)
	if got.State != entity.AccountMoveFailed || !strings.Contains(got.Why, "laptop") {
		t.Errorf("it is %+v, want it failed, with the machine named", got)
	}
	if len(e.workspaces(t, movingFrom)) != 2 || len(*e.events) != 0 {
		t.Error("something moved")
	}
	// It may be tried again at once, and the machine turned off is not waited for.
	if err := e.db.Model(&model.Machine{}).Where("id = 4").UpdateColumn("last_seen_at", time.Now().Add(-time.Hour).UTC()).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	var s model.Session
	if err := e.db.Take(&s, 5).Error; err != nil || s.UserID != movingTo || !s.StopAsked {
		t.Errorf("its agent's row is %+v: %v, want it along, to stop once the machine is back", s, err)
	}
}

func TestMoveAccount_IsRefusedBeforeAnythingStops(t *testing.T) {
	e := newMoveEnv(t)
	no := errors.New("no")
	ask := func(from, to int64, allowed base.AccountCheck) error {
		return e.c.MoveAccount(context.Background(), entity.MoveAccountRequest{UserID: from, ToUserID: to, SupervisorName: "old"}, allowed, MoveAsks{Used: unusedSupervisor})
	}
	for name, tc := range map[string]struct {
		got, want error
	}{
		"no check":     {ask(movingFrom, movingTo, nil), errNoCheck},
		"no account":   {ask(0, movingTo, mayMove), errInvalidAccount},
		"root's":       {ask(rootaccount.ID, movingTo, mayMove), entity.ErrMoveRoot},
		"to itself":    {ask(movingFrom, movingFrom, mayMove), entity.ErrMoveToItself},
		"the check's":  {ask(movingFrom, movingTo, func(*gorm.DB) error { return no }), no},
		"to one gone":  {ask(movingFrom, 99, mayMove), base.ErrNotFound},
		"with no hold": {whyNotMoved(base.ErrMoveLost), entity.ErrMoveInterrupted},
	} {
		if !errors.Is(tc.got, tc.want) {
			t.Errorf("%s: %v, want %v", name, tc.got, tc.want)
		}
	}
	for _, name := range []string{"", " ", strings.Repeat("é", maxWorkspaceNameRunes+1), " supervisor"} {
		req := entity.MoveAccountRequest{UserID: movingFrom, ToUserID: movingTo, SupervisorName: name}
		if err := e.c.MoveAccount(context.Background(), req, mayMove, MoveAsks{Used: unusedSupervisor}); !errors.Is(err, errSupervisorName) {
			t.Errorf("with the other supervisor called %q: %v", name, err)
		}
	}
	if err := e.db.Create(&model.AccountImportJob{ID: 1, UserID: movingFrom, Status: model.AccountImportRunning}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.move(); !errors.Is(err, entity.ErrMoveImportRunning) {
		t.Errorf("with an import running: %v", err)
	}
	if e.conn.kills != 0 || e.state(t).State != entity.AccountMoveNone {
		t.Error("a refused move stopped an agent, or is kept")
	}
}

// A server that stops leaves nothing half done, and says so.
func TestMoveAccount_EndsWithTheServer(t *testing.T) {
	e := newMoveEnv(t)
	e.conn.deaf = true
	ctx, stop := context.WithCancel(context.Background())
	stop()
	e.c.movesRun.Store(&ctx)
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t); got.State != entity.AccountMoveFailed || got.Why != entity.ErrMoveInterrupted.Message {
		t.Errorf("it is %+v, want it interrupted", got)
	}
	// One whose server died says nothing itself.
	if err := e.db.Model(&model.AccountMove{}).Where("1 = 1").UpdateColumn("failed", "").Error; err != nil {
		t.Fatal(err)
	}
	if got := e.state(t); got.State != entity.AccountMoveFailed || got.Why != entity.ErrMoveInterrupted.Message {
		t.Errorf("after a crash it is %+v, want it interrupted", got)
	}
	if len(e.workspaces(t, movingFrom)) != 2 {
		t.Error("something moved")
	}
}

func TestAddOnMoveAccount(t *testing.T) {
	e := newMoveEnv(t)
	of := func() AccountMoveController { return e.c }
	move, state := AddOnMoveAccount(of, "authn"), AddOnAccountMove(of)
	var refusal *addon.Refusal
	if err := move(context.Background(), addon.AccountMove{FromUserID: movingFrom, ToUserID: movingFrom}, mayMove); !errors.As(err, &refusal) {
		t.Errorf("to itself: %v, want a refusal", err)
	}
	m := addon.AccountMove{FromUserID: movingFrom, ToUserID: movingTo, SupervisorName: "supervisor (Acme)"}
	merges := AddOnAccountMerges(of)
	if _, err := merges(context.Background(), addon.AccountMove{ToUserID: movingTo}); err == nil {
		t.Error("the merges of no account are listed")
	}
	if _, err := merges(context.Background(), addon.AccountMove{FromUserID: movingFrom, ToUserID: 99}); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("with an account that is not there: %v", err)
	}
	apart := m
	apart.Apart = func(_ *gorm.DB, all []addon.WorkspaceMerge) ([]int64, error) { return []int64{all[0].WorkspaceID}, nil }
	if got, err := merges(context.Background(), apart); err != nil || len(got) != 0 {
		t.Errorf("with the two kept apart: %+v, %v", got, err)
	}
	if err := move(context.Background(), m, mayMove); !errors.As(err, &refusal) {
		t.Errorf("with a list nobody saw: %v, want a refusal", err)
	}
	var err error
	if m.Merges, err = merges(context.Background(), m); err != nil || len(m.Merges) != 1 || m.Merges[0].OtherID != 3 {
		t.Fatalf("the list is %+v: %v", m.Merges, err)
	}
	if err := move(context.Background(), m, mayMove); err != nil {
		t.Fatal(err)
	}
	if got, err := state(context.Background(), movingFrom); err != nil || got.State != addon.AccountMoveMoved || got.ToUserID != movingTo {
		t.Errorf("it is %+v: %v", got, err)
	}
	if conns, err := e.db.DB(); err == nil {
		_ = conns.Close()
	}
	if _, err := state(context.Background(), movingFrom); err == nil {
		t.Error("with the database away it says nothing")
	}
}

// failingMoves is a repository some of whose steps fail.
type failingMoves struct {
	base.Repository
	keep, stop, move, release, read, list, follow error
	panics                                        bool
}

func (r *failingMoves) KeepAccountMove(ctx context.Context, userID int64, holder string, until time.Time) error {
	if r.panics {
		panic("a bug")
	}
	return cmp.Or(r.keep, r.Repository.KeepAccountMove(ctx, userID, holder, until))
}

func (r *failingMoves) StopAccountAgents(ctx context.Context, userID int64, also []int64) ([]model.AccountAgent, error) {
	agents, err := r.Repository.StopAccountAgents(ctx, userID, also)
	return agents, cmp.Or(r.stop, err)
}

func (r *failingMoves) MoveAccount(ctx context.Context, m model.AccountMoveRequest, quiet time.Time, check base.AccountCheck, used func(base.Tx, int64) (bool, error)) (model.MovedAccount, error) {
	if r.move != nil {
		return model.MovedAccount{}, r.move
	}
	return r.Repository.MoveAccount(ctx, m, quiet, check, used)
}

func (r *failingMoves) ReleaseAccountMove(ctx context.Context, userID int64, holder, why string) error {
	if r.release != nil {
		return r.release
	}
	return r.Repository.ReleaseAccountMove(ctx, userID, holder, why)
}

func (r *failingMoves) GetAccountMove(ctx context.Context, userID int64) (model.AccountMove, error) {
	m, err := r.Repository.GetAccountMove(ctx, userID)
	return m, cmp.Or(r.read, err)
}

func (r *failingMoves) ListFollowing(ctx context.Context) ([]int64, error) {
	return []int64{movingFrom}, r.list
}

func (r *failingMoves) FollowAccountMove(ctx context.Context, userID int64) (bool, error) {
	return true, cmp.Or(r.follow, func() error { _, err := r.Repository.FollowAccountMove(ctx, userID); return err }())
}

// Whatever goes wrong, the account is let go of, nothing has moved, and what the
// person reads tells nothing of the server.
func TestMoveAccount_SaysWhatWentWrong(t *testing.T) {
	secret := errors.New("pq: password authentication failed")
	for name, tc := range map[string]struct {
		with failingMoves
		want string
	}{
		"holding on":  {failingMoves{keep: secret}, "Something went wrong"},
		"stopping":    {failingMoves{stop: secret}, "Something went wrong"},
		"moving":      {failingMoves{move: secret}, "Something went wrong"},
		"a panic":     {failingMoves{panics: true}, "Something went wrong"},
		"the hold":    {failingMoves{move: base.ErrMoveLost}, entity.ErrMoveInterrupted.Message},
		"saying so":   {failingMoves{move: secret, release: secret}, ""},
		"an agent":    {failingMoves{move: base.ErrAgentRunning}, entity.ErrMoveAgentStarted.Message},
		"an importer": {failingMoves{move: base.ErrImportRunning}, entity.ErrMoveImportRunning.Message},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMoveEnv(t)
			r := tc.with
			r.Repository = e.c.repository
			e.c.repository = &r
			if err := e.move(); err != nil {
				t.Fatal(err)
			}
			got := e.state(t)
			if tc.want == "" {
				if got.State != entity.AccountMoveStopping {
					t.Errorf("it is %+v, want it held until that runs out", got)
				}
			} else if got.State != entity.AccountMoveFailed || !strings.HasPrefix(got.Why, tc.want) {
				t.Errorf("it is %+v, want it failed with %q", got, tc.want)
			}
			if len(e.workspaces(t, movingFrom)) != 2 {
				t.Error("something moved")
			}
		})
	}
	e := newMoveEnv(t)
	r := &failingMoves{Repository: e.c.repository, read: secret, list: secret, follow: secret}
	e.c.repository = r
	if _, err := e.c.AccountMove(context.Background(), movingFrom); !errors.Is(err, secret) {
		t.Errorf("a state that cannot be read: %v", err)
	}
	// Tried again at the next round, and not at all once the server stops.
	e.c.followMoves(context.Background())
	stopped, stop := context.WithCancel(context.Background())
	stop()
	e.c.followMoves(writepass.WithRounds(stopped, noRounds{}))
}

// noRounds is a server that is stopping.
type noRounds struct{}

func (noRounds) Begin(context.Context) (func(), bool) { return nil, false }

// A server that stops before the move itself leaves it undone too, and a second
// move in a row finds the job told already.
func TestMoveAccount_StopsBetweenTheSteps(t *testing.T) {
	e := newMoveEnv(t)
	ctx := writepass.WithRounds(context.Background(), noRounds{})
	e.c.movesRun.Store(&ctx)
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t); got.Why != entity.ErrMoveInterrupted.Message {
		t.Errorf("before the agents are asked it is %+v", got)
	}
	once := &firstRound{}
	ctx = writepass.WithRounds(context.Background(), once)
	e.c.movesRun.Store(&ctx)
	if err := e.db.Model(&model.Session{}).Where("1 = 1").UpdateColumn("status", "exited").Error; err != nil {
		t.Fatal(err)
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t); got.Why != entity.ErrMoveInterrupted.Message || len(e.workspaces(t, movingFrom)) != 2 {
		t.Errorf("once they have stopped it is %+v", got)
	}
	e.c.movesRun.Store(nil)
	e.c.movesNotify <- struct{}{}
	e.c.revokesGitLab(t, e.db)
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t); got.State != entity.AccountMoveMoved {
		t.Errorf("at last it is %+v", got)
	}
}

// firstRound is a server that stops after one round of work.
type firstRound struct{ begun bool }

func (r *firstRound) Begin(context.Context) (func(), bool) {
	first := !r.begun
	r.begun = true
	return func() {}, first
}

// revokesGitLab gives both accounts a connection: the one that moves ends.
func (c *controller) revokesGitLab(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Create(&[]model.GitLabConnection{{ID: 91, UserID: movingFrom}, {ID: 92, UserID: movingTo}}).Error; err != nil {
		t.Fatal(err)
	}
}

// An export whose end cannot be recorded is still a file the person has, with a
// cap and without: the account is only held for longer.
func TestAnExportWhoseEndIsNotRecordedIsNoFailure(t *testing.T) {
	e := newMoveEnv(t)
	if err := e.db.Migrator().DropTable(&model.AccountExport{}); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{0, 5} {
		if err := e.c.uncounted(context.Background(), 1, limit, nil); err != nil {
			t.Errorf("with a cap of %d the export fails: %v", limit, err)
		}
	}
}

func TestMoveAccount_SkillFiles(t *testing.T) {
	doc := func(name string) string { return "---\nname: " + name + "\ndescription: instructions\n---\n" }
	e := newMoveEnv(t)
	store := newSkillEnv(t)
	e.c.skillStorage = store.c.skillStorage
	e.c.idgen = store.c.idgen
	for _, s := range []model.Skill{{ID: 10, UserID: movingFrom, Name: "release"}, {ID: 11, UserID: movingFrom, Name: "check"}, {ID: 12, UserID: movingTo, Name: "release"}} {
		raw := doc(s.Name) + "Use /release and skill://release."
		f, err := e.c.storeSkillFile(s, "SKILL.md", []byte(raw), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		s.TotalBytes, f.SkillID = len(raw), s.ID
		if err := errors.Join(e.db.Create(&s).Error, e.db.Create(&f).Error); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []model.Skill{{ID: 10, Name: "release-2"}, {ID: 11, Name: "check"}, {ID: 12, Name: "release"}} {
		var f model.SkillFile
		if err := e.db.Where("skill_id = ?", s.ID).Take(&f).Error; err != nil {
			t.Fatal(err)
		}
		got, err := e.c.skillStorage.LoadRaw(f.StorageID)
		want, version := "release-2", int64(2)
		if s.ID == 12 {
			want, version = "release", 1
		}
		if err != nil || string(got) != doc(s.Name)+"Use /"+want+" and skill://"+want+"." || f.Version != version || f.SizeBytes != len(got) {
			t.Errorf("skill %d: %q, %+v, %v", s.ID, got, f, err)
		}
	}
	if n := store.blobs(t); n != 3 {
		t.Errorf("%d blobs, want 3", n)
	}
}

func TestMoveAccount_SkillFileRollback(t *testing.T) {
	e := newSkillEnv(t)
	m := model.AccountMoveRequest{ToUserID: skOther}
	e.c.moveSkillFiles(&m)
	s := model.Skill{ID: 1, UserID: skUser, Name: "new"}
	f, err := e.c.storeSkillFile(s, "SKILL.md", []byte("no frontmatter"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	same := func(text string) string { return text }
	change := func(string) string { return "new text" }
	for _, tc := range []struct {
		file    model.SkillFile
		renamed bool
		rewrite func(string) string
		fails   bool
	}{
		{model.SkillFile{StorageID: "missing"}, false, same, true},
		{f, true, same, true},
		{f, false, same, false},
		{f, false, func(string) string { return strings.Repeat("x", 1<<20) }, true},
		{f, false, change, false},
	} {
		if err := m.RewriteSkill(s, &tc.file, tc.renamed, tc.rewrite); (err != nil) != tc.fails {
			t.Fatalf("%s: %v", tc.file.StorageID, err)
		}
	}
	m.FinishSkills(false)
	if n := e.blobs(t); n != 1 {
		t.Fatalf("%d blobs after rollback", n)
	}
	e.c.skillStorage = &failingStorage{Service: e.c.skillStorage}
	if err := m.RewriteSkill(s, &f, false, change); err == nil {
		t.Fatal("ignored a failed write")
	}
	m.FinishSkills(false)
}
