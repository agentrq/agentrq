// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	return e.c.MoveAccount(context.Background(), entity.MoveAccountRequest{UserID: movingFrom, ToUserID: movingTo, SupervisorName: "supervisor (Acme)", By: "test"}, mayMove, unusedSupervisor)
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

// A used supervisor stays under its new name, and its agents' tools end.
func TestMoveAccount_KeepsASupervisorThatWasUsed(t *testing.T) {
	e := newMoveEnv(t)
	if err := e.db.Create(&model.Task{ID: 9, WorkspaceID: 3, UserID: movingTo, Title: "theirs"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.move(); err != nil {
		t.Fatal(err)
	}
	var name string
	e.db.Model(&model.Workspace{}).Where("id = 3").Pluck("name", &name)
	if name != "supervisor (Acme)" {
		t.Errorf("the used one is called %q", name)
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
		return e.c.MoveAccount(context.Background(), entity.MoveAccountRequest{UserID: from, ToUserID: to}, allowed, unusedSupervisor)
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
	if err := move(context.Background(), addon.AccountMove{FromUserID: movingFrom, ToUserID: movingTo}, mayMove); err != nil {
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
