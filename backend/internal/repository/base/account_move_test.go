// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	amFrom  = int64(7000)
	amTo    = int64(8000)
	amOther = int64(9000)
)

func nobodyUsed(Tx, int64) (bool, error) { return false, nil }

var amRequest = model.AccountMoveRequest{UserID: amFrom, ToUserID: amTo, Holder: "run", SupervisorName: "supervisor-old"}

// forEachAccountMoveDB has an account with a row in every table, one it goes to
// that has nothing, and a third with a row in every table too.
func forEachAccountMoveDB(t *testing.T, fn func(t *testing.T, db *gorm.DB, r Repository)) {
	t.Helper()
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		migrateAll(t, db)
		r := keptByAddOn(t, db)
		seedAccount(t, db, amFrom, "a")
		seedAccount(t, db, amOther, "c")
		mustCreate(t, db, &model.User{ID: amTo, Email: "b", Name: "b"})
		for _, m := range []any{&model.AccountMove{}, &model.AccountDeletion{}} {
			if err := db.Where("1 = 1").Delete(m).Error; err != nil {
				t.Fatal(err)
			}
		}
		// An import that ended, and an agent that did.
		if err := errors.Join(
			db.Model(&model.AccountImportJob{}).Where("1 = 1").UpdateColumn("status", model.AccountImportDone).Error,
			db.Model(&model.Session{}).Where("1 = 1").UpdateColumn("status", "exited").Error,
		); err != nil {
			t.Fatal(err)
		}
		fn(t, db, r)
	})
}

func holdMove(t *testing.T, r Repository) {
	t.Helper()
	if err := r.HoldAccountMove(context.Background(), amRequest, time.Now().Add(time.Minute), allowed); err != nil {
		t.Fatalf("hold: %v", err)
	}
}

func accountRowsOf(db *gorm.DB, m any, userID int64) int64 {
	return countRows(db.Unscoped(), freshModel(m), "user_id = ?", userID)
}

// Every table that names an account is in one group, and a move gives the other
// account the rows of those that go along. A new table fails this until it has
// its place.
func TestMoveAccount_EveryTableHasItsPlace(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		holdMove(t, r)
		if _, err := r.MoveAccount(ctx, amRequest, time.Now().Add(-time.Minute), allowed, nobodyUsed); err != nil {
			t.Fatalf("move: %v", err)
		}
		check := func(when string, followed bool) {
			for _, m := range model.Migrated() {
				if !hasAccount(t, db, m) {
					continue
				}
				var groups int
				for _, g := range [][]any{accountRows, followingRows, stayingRows, ownRows} {
					if anyOf(g, m) {
						groups++
					}
				}
				name := modelName(m)
				if groups != 1 {
					t.Errorf("%s names an account and is in %d of the groups of a move, want 1", name, groups)
					continue
				}
				if name == "AccountMove" || name == "AccountDeletion" { // there is none
					continue
				}
				goes := anyOf(accountRows, m) || name == "Machine" || followed && anyOf(followingRows, m)
				from, to := accountRowsOf(db, m, amFrom), accountRowsOf(db, m, amTo)
				if name == "EnrolmentCode" {
					if to != 0 {
						t.Errorf("%s: %d codes went along", when, to)
					}
				} else if goes && (from != 0 || to != 1) || !goes && (from != 1 || to != 0) {
					t.Errorf("%s: %s has %d rows of the account left and %d of the other, goes along: %v", when, name, from, to, goes)
				}
				if n := accountRowsOf(db, m, amOther); n != 1 {
					t.Errorf("%s: %s has %d rows of an account that did not move, want 1", when, name, n)
				}
			}
		}
		check("moved", false)
		if done, err := r.FollowAccountMove(ctx, amFrom); err != nil || !done {
			t.Fatalf("follow: %v, done %v", err, done)
		}
		check("followed", true)
		if _, err := r.GetAccountMove(ctx, amFrom); !errors.Is(err, ErrNotFound) {
			t.Errorf("its record afterwards: %v, want it gone", err)
		}
		var mc model.Machine
		if err := db.Where("user_id = ?", amTo).Take(&mc).Error; err != nil || mc.FormerUserID != amFrom {
			t.Errorf("the machine is of %d and was of %d: %v", mc.UserID, mc.FormerUserID, err)
		}
	})
}

// A table with a unique key that names an account and goes along has its rule.
func TestMoveAccount_NamesBothHave(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db,
			&model.Event{ID: 1, UserID: amTo, Name: "a"}, &model.Skill{ID: 1, UserID: amTo, Name: "a", WorkspaceID: amFrom, TeamWorkspaceID: amFrom},
			&model.AccountSetting{UserID: amTo, Name: "a", Value: "theirs"}, &model.GitLabConnection{UserID: amTo})
		if err := db.Model(&model.Task{}).Where("user_id = ?", amFrom).UpdateColumns(map[string]any{"event_id": amFrom, "body": "do it"}).Error; err != nil {
			t.Fatal(err)
		}
		holdMove(t, r)
		got, err := r.MoveAccount(context.Background(), amRequest, time.Now(), allowed, nobodyUsed)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []any{&model.Event{}, &model.Skill{}} {
			var names []string
			db.Model(m).Where("user_id = ?", amTo).Order("id").Pluck("name", &names)
			if len(names) != 2 || names[0] != "a" || names[1] == "a" {
				t.Errorf("%s of both are called %v, want both kept and the other account's name as it was", modelName(m), names)
			}
		}
		if len(got.Renamed) != 2 || got.GitLab == nil {
			t.Errorf("answered %+v, want two renamed and the GitLab connection that was left", got)
		}
		if n := countRows(db, &model.AccountSetting{}, "user_id = ? AND value = ?", amTo, "theirs"); n != 1 {
			t.Error("the setting the other account had is gone")
		}
	})
}

func TestMoveAccount_Refuses(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		move := func() error {
			_, err := r.MoveAccount(ctx, amRequest, time.Now().Add(-time.Minute), allowed, nobodyUsed)
			return err
		}
		if err := move(); !errors.Is(err, ErrMoveLost) {
			t.Errorf("without a hold: %v", err)
		}
		soon := time.Now().Add(time.Minute)
		set := func(m any, where string, id int64, col string, v any) {
			t.Helper()
			if err := db.Model(m).Where(where, id).UpdateColumn(col, v).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range []int64{amFrom} {
			set(&model.AccountImportJob{}, "user_id = ?", id, "status", model.AccountImportRunning)
			if err := r.HoldAccountMove(ctx, amRequest, soon, allowed); !errors.Is(err, ErrImportRunning) {
				t.Errorf("with an import running: %v", err)
			}
			set(&model.AccountImportJob{}, "user_id = ?", id, "status", model.AccountImportDone)
			set(&model.AccountExport{}, "user_id = ?", id, "busy_until", soon)
			if err := r.HoldAccountMove(ctx, amRequest, soon, allowed); !errors.Is(err, ErrExportRunning) {
				t.Errorf("with an export running: %v", err)
			}
			set(&model.AccountExport{}, "user_id = ?", id, "busy_until", nil)
		}
		no := errors.New("no")
		if err := r.HoldAccountMove(ctx, amRequest, soon, func(*gorm.DB) error { return no }); !errors.Is(err, no) {
			t.Errorf("a check's no: %v", err)
		}
		holdMove(t, r)
		back := model.AccountMoveRequest{UserID: amTo, ToUserID: amOther, Holder: "two"}
		if err := r.HoldAccountMove(ctx, back, soon, allowed); !errors.Is(err, ErrAccountMoving) {
			t.Errorf("a second move of an account in one: %v", err)
		}
		if _, err := r.CreateSession(ctx, model.Session{ID: 5, UserID: amFrom, WorkspaceID: amFrom, MachineID: amFrom}, false); !errors.Is(err, ErrAccountMoving) {
			t.Errorf("an agent started meanwhile: %v", err)
		}
		// An agent on a machine that is there, then on one that is away.
		set(&model.Session{}, "user_id = ?", amFrom, "status", "running")
		set(&model.Machine{}, "user_id = ?", amFrom, "last_seen_at", time.Now().UTC())
		agents, err := r.StopAccountAgents(ctx, amFrom)
		if err != nil || len(agents) != 1 || agents[0].MachineName != "a" || countRows(db, &model.Session{}, "user_id = ? AND stop_asked = ?", amFrom, true) != 1 {
			t.Errorf("agents to stop %+v: %v", agents, err)
		}
		if err := move(); !errors.Is(err, ErrAgentRunning) {
			t.Errorf("with an agent running: %v", err)
		}
		if accountRowsOf(db, &model.Workspace{}, amFrom) != 1 {
			t.Error("a refused move took the workspace")
		}
		if err := r.KeepAccountMove(ctx, amFrom, "two", soon); !errors.Is(err, ErrMoveLost) {
			t.Errorf("another run's hold: %v", err)
		}
		if err := r.KeepAccountMove(ctx, amFrom, "run", soon); err != nil {
			t.Error(err)
		}
		set(&model.Machine{}, "user_id = ?", amFrom, "last_seen_at", time.Now().Add(-time.Hour).UTC())
		if err := move(); err != nil {
			t.Errorf("with its machine away: %v", err)
		}
		if err := r.ReleaseAccountMove(ctx, amFrom, "run", "no"); err != nil {
			t.Error(err)
		}
		if ids, err := r.ListFollowing(ctx); err != nil || !slices.Equal(ids, []int64{amFrom}) {
			t.Errorf("following %v: %v, want the moved account, whatever is released", ids, err)
		}
	})
}

func TestMoveAccount_RefusesBesideAnOlderServer(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		if db.Name() != "postgres" {
			t.Skip("only a server in cluster mode, which is on Postgres, holds a node number")
		}
		must := func(sql string) {
			t.Helper()
			if err := db.Exec(sql).Error; err != nil {
				t.Fatal(err)
			}
		}
		must("CREATE TABLE cluster_node_leases (node smallint PRIMARY KEY, token text, expires_at timestamptz, released_at timestamptz, moves_token text)")
		must("INSERT INTO cluster_node_leases VALUES (1, 'x', now() + interval '1 hour', NULL, 'x'), (2, 'y', now() + interval '1 hour', NULL, NULL)")
		hold := func() error {
			return r.HoldAccountMove(context.Background(), amRequest, time.Now().Add(time.Minute), allowed)
		}
		if err := hold(); !errors.Is(err, ErrOlderServer) {
			t.Errorf("beside an older server: %v", err)
		}
		must("UPDATE cluster_node_leases SET expires_at = now() - interval '1 hour' WHERE node = 2")
		if err := hold(); err != nil {
			t.Errorf("once it is gone: %v", err)
		}
	})
}
