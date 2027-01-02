// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	amFrom  = int64(7000)
	amTo    = int64(8000)
	amOther = int64(9000)
)

func nobodyUsed(Tx, int64) (bool, error) { return false, nil }

// allApart merges nothing: what these tests are of came before the merge.
func allApart(_ *gorm.DB, merges []model.WorkspaceMerge) ([]int64, error) {
	var ids []int64
	for _, p := range merges {
		ids = append(ids, p.WorkspaceID)
	}
	return ids, nil
}

var amRequest = model.AccountMoveRequest{UserID: amFrom, ToUserID: amTo, OnePerson: true, Holder: "run", SupervisorName: "supervisor-old", Apart: allApart,
	EventRenamed: func(body, taskID, name, payloadGuidelines string) string {
		return strings.Replace(body, "publish a of "+taskID, "publish "+name+" of "+taskID+payloadGuidelines, 1)
	}}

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
		for _, m := range []any{&model.AccountMove{}, &model.AccountDeletion{}, &model.MovedSkill{}} {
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
				if name == "AccountMove" || name == "AccountDeletion" || name == "MovedSkill" { // there is none
					continue
				}
				goes := anyOf(accountRows, m) || name == "Machine" || name == "AgentNote" || followed && anyOf(followingRows, m)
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
			&model.GitLabConnection{UserID: amTo})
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
		agents, err := r.StopAccountAgents(ctx, amFrom, nil)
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
		must("CREATE TABLE cluster_node_leases (node smallint PRIMARY KEY, token text, expires_at timestamptz, released_at timestamptz)")
		must("INSERT INTO cluster_node_leases VALUES (3, 'z', now() + interval '1 hour', NULL)")
		if err := r.HoldAccountMove(context.Background(), amRequest, time.Now().Add(time.Minute), allowed); !errors.Is(err, ErrOlderServer) {
			t.Errorf("where no server that knows of a move has started: %v", err)
		}
		must("DELETE FROM cluster_node_leases")
		must("ALTER TABLE cluster_node_leases ADD COLUMN moves_token text")
		must("INSERT INTO cluster_node_leases VALUES (1, 'x', now() + interval '1 hour', NULL, 'x'), (2, 'y', now() + interval '1 hour', NULL, NULL)")
		hold := func() error {
			return r.HoldAccountMove(context.Background(), amRequest, time.Now().Add(time.Minute), allowed)
		}
		if err := hold(); !errors.Is(err, ErrOlderServer) {
			t.Errorf("beside an older server: %v", err)
		}
		failEach(t, db, func() error {
			if err := hold(); !errors.Is(err, ErrOlderServer) {
				return err
			}
			return nil
		}, func(int) {})
		must("UPDATE cluster_node_leases SET expires_at = now() - interval '1 hour' WHERE node = 2")
		if err := hold(); err != nil {
			t.Errorf("once it is gone: %v", err)
		}
	})
}

// While its agents are being stopped an account is neither deleted, emptied,
// exported nor imported into. Once it has moved, emptying it, or the account all
// went to, first has the rest follow: nothing of one is deleted with the other.
func TestMoveAccount_KeepsTheAccountFromEndingMeanwhile(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), time.Now().UTC()
		holdMove(t, r)
		for _, id := range []int64{amFrom, amTo} {
			_, emptied := r.EmptyAccount(ctx, id, now, allowed)
			_, imported := r.CreateAccountImportJob(ctx, model.AccountImportJob{ID: 1, UserID: id, Kind: "account", CreatedAt: now})
			for what, err := range map[string]error{
				"deleted":  r.DeleteAccount(ctx, id, now),
				"emptied":  emptied,
				"exported": r.RecordAccountExport(ctx, model.AccountExport{ID: 1, UserID: id, CreatedAt: now}),
				"imported": imported,
			} {
				if !errors.Is(err, ErrAccountMoving) {
					t.Errorf("account %d %s while it is held: %v", id, what, err)
				}
			}
		}
		if _, err := r.MoveAccount(ctx, amRequest, now, allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		if _, err := r.EmptyAccount(ctx, amFrom, now, allowed); err != nil {
			t.Fatalf("emptied once all has moved: %v", err)
		}
		if n := accountRowsOf(db, &model.Message{}, amTo); n != 1 {
			t.Errorf("the other account has %d messages, want the one that moved", n)
		}
		if n := countRows(db, &model.AccountMove{}, "1 = 1"); n != 0 {
			t.Errorf("%d moves are still to follow", n)
		}
	})
}

// A supervisor is unused only when nothing was ever saved on it or names it.
func TestMoveAccount_AUsedSupervisorStays(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	fresh := model.Workspace{ID: 50, UserID: amTo, Name: model.SupervisorWorkspaceName, CreatedAt: now, UpdatedAt: now}
	for name, tc := range map[string]struct {
		change func(w *model.Workspace)
		rows   []any
		used   bool
		stays  bool
	}{
		"as it was made":  {},
		"changed":         {change: func(w *model.Workspace) { w.UpdatedAt = now.Add(time.Minute) }, stays: true},
		"with a task":     {rows: []any{&model.Task{ID: 51, WorkspaceID: 50, UserID: amTo}}, stays: true},
		"with a memory":   {rows: []any{&model.Memory{ID: 51, WorkspaceID: 50, UserID: amTo, Name: "memory.md"}}, stays: true},
		"with a fork":     {rows: []any{&model.Workspace{ID: 51, UserID: amTo, Name: "fork", ForkOfID: 50, CreatedAt: now, UpdatedAt: now}}, stays: true},
		"to an add-on":    {used: true, stays: true},
		"only statistics": {rows: []any{&model.Telemetry{WorkspaceID: 50, UserID: amTo, OccurredAt: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			db, _ := crudDB(t)
			migrateAll(t, db)
			r := keptByAddOn(t, db)
			w := fresh
			if tc.change != nil {
				tc.change(&w)
			}
			mustCreate(t, db, &model.User{ID: amFrom, Email: "a"}, &model.User{ID: amTo, Email: "b"}, &w,
				&model.Workspace{ID: 60, UserID: amFrom, Name: model.SupervisorWorkspaceName})
			mustCreate(t, db, tc.rows...)
			holdMove(t, r)
			got, err := r.MoveAccount(context.Background(), amRequest, now, allowed, func(Tx, int64) (bool, error) { return tc.used, nil })
			if err != nil {
				t.Fatal(err)
			}
			var kept []model.Workspace
			if err := db.Where("id = 50").Find(&kept).Error; err != nil {
				t.Fatal(err)
			}
			if tc.stays != (len(kept) == 1) || tc.stays != (got.RenamedWorkspaceID == 50) || tc.stays == (got.DeletedWorkspaceID == 50) {
				t.Fatalf("it stays: %v, answered %+v, want it to stay: %v", len(kept) == 1, got, tc.stays)
			}
			if tc.stays && kept[0].Name != amRequest.SupervisorName {
				t.Errorf("it is called %q", kept[0].Name)
			}
			if n := countRows(db, &model.Workspace{}, "user_id = ? AND name = ? AND fork_of_id = 0", amTo, model.SupervisorWorkspaceName); n != 1 {
				t.Errorf("the account has %d supervisors, want the one that came", n)
			}
		})
	}
}

// A task that publishes an event says the name the event goes by.
func TestMoveAccount_ARenamedEventIsRenamedInItsTasks(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		id := monoflake.ID(70).String()
		mustCreate(t, db, &model.Event{ID: 1, UserID: amTo, Name: "a"},
			&model.Task{ID: 70, UserID: amFrom, WorkspaceID: amFrom, EventID: amFrom, Body: "publish a of " + id},
			&model.Task{ID: 71, UserID: amFrom, WorkspaceID: amFrom, EventID: amFrom, Body: "says nothing"})
		if err := db.Model(&model.Event{}).Where("id = ?", amFrom).UpdateColumn("payload_guidelines", ", with care").Error; err != nil {
			t.Fatal(err)
		}
		holdMove(t, r)
		if _, err := r.MoveAccount(context.Background(), amRequest, time.Now(), allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		var bodies []string
		if err := db.Model(&model.Task{}).Where("id IN (70, 71)").Order("id").Pluck("body", &bodies).Error; err != nil {
			t.Fatal(err)
		}
		if want := "publish a_2 of " + id + ", with care"; len(bodies) != 2 || bodies[0] != want || bodies[1] != "says nothing" {
			t.Errorf("the tasks say %q", bodies)
		}
	})
}

// The account somebody goes on working in keeps what it does from then on.
func TestFollowAccountMove_LeavesWhatIsNew(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		holdMove(t, r)
		if _, err := r.MoveAccount(ctx, amRequest, time.Now(), allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		later := time.Now().Add(time.Hour).Unix()
		mustCreate(t, db, &model.Workspace{ID: 80, UserID: amFrom, Name: "new"}, &model.Task{ID: 81, UserID: amFrom, WorkspaceID: 80},
			&model.Message{ID: 82, UserID: amFrom, TaskID: 81}, &model.Telemetry{UserID: amFrom, WorkspaceID: 80, OccurredAt: 1}, &model.Telemetry{UserID: amFrom, OccurredAt: later})
		if done, err := r.FollowAccountMove(ctx, amFrom); err != nil || !done {
			t.Fatalf("follow: %v, done %v", err, done)
		}
		if m, n := accountRowsOf(db, &model.Message{}, amFrom), accountRowsOf(db, &model.Telemetry{}, amFrom); m != 1 || n != 2 {
			t.Errorf("it keeps %d messages and %d events, want its new 1 and 2", m, n)
		}
		if done, err := r.FollowAccountMove(ctx, amOther); err != nil || !done {
			t.Errorf("of an account that did not move: %v, done %v", err, done)
		}
	})
}

// failAnyNth is failNth, of the statements written as SQL too.
func failAnyNth(db *gorm.DB, n int) *int {
	count := failNth(db, n)
	_ = db.Callback().Raw().Before("gorm:raw").Register("test:nth", func(tx *gorm.DB) {
		if *count++; *count == n {
			_ = tx.AddError(errInjected)
		}
	})
	return count
}

// failEach fails one statement after the other of do, and says how many it has
// once it ends with none failing.
func failEach(t *testing.T, db *gorm.DB, do func() error, then func(n int)) int {
	t.Helper()
	for n := 1; ; n++ {
		ran := failAnyNth(db, n)
		err := do()
		reached := *ran >= n
		failAnyNth(db, 0)
		if !reached {
			if err != nil {
				t.Fatalf("with none failing: %v", err)
			}
			return n - 1
		}
		if !errors.Is(err, errInjected) {
			t.Fatalf("statement %d failed, and it answered %v", n, err)
		}
		then(n)
	}
}

// Whichever statement fails, every row is as it was, and all goes on when it is
// tried again: the hold, the move, and what follows.
func TestMoveAccount_IsAllOrNothing(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
		id := monoflake.ID(70).String()
		mustCreate(t, db,
			&model.Skill{ID: 1, UserID: amFrom, Name: "ship", Description: "/ship"},
			&model.Skill{ID: 2, UserID: amTo, Name: "ship"},
			&model.Skill{ID: 3, UserID: amTo, Name: "a", WorkspaceID: amFrom, TeamWorkspaceID: amFrom},
			&model.Memory{ID: 1, UserID: amFrom, WorkspaceID: amFrom, Name: "read.md", Content: "/ship"},
			&model.Preset{ID: 1, UserID: amFrom, Body: "/ship"},
			&model.Task{ID: 71, UserID: amFrom, WorkspaceID: 60, Title: "/ship", Status: "notstarted"},
			&model.Workspace{ID: 60, UserID: amFrom, Name: model.SupervisorWorkspaceName, Description: "/ship", SelfLearningLoopNote: "/ship"},
			&model.Workspace{ID: 61, UserID: amTo, Name: model.SupervisorWorkspaceName, CreatedAt: now, UpdatedAt: now},
			&model.Workspace{ID: 62, UserID: amTo, Name: model.SupervisorWorkspaceName, CreatedAt: now, UpdatedAt: now.Add(time.Minute)},
			&model.Event{ID: 1, UserID: amTo, Name: "a"}, &model.GitLabConnection{UserID: amTo}, &model.AgentTokenNumber{UserID: amTo, Number: 4},
			&model.Task{ID: 70, UserID: amFrom, WorkspaceID: amFrom, EventID: amFrom, Body: "publish a of " + id})
		if err := db.Model(&model.AgentTokenNumber{}).Where("user_id = ?", amFrom).UpdateColumn("number", 3).Error; err != nil {
			t.Fatal(err)
		}
		same := func(what string, before map[string][]string) func(int) {
			return func(n int) {
				t.Helper()
				after := everyRow(t, db)
				for table, rows := range before {
					if !slices.Equal(rows, after[table]) {
						t.Fatalf("statement %d of %s failed, and %s is\n%v, want\n%v", n, what, table, after[table], rows)
					}
				}
			}
		}
		failEach(t, db, func() error {
			return r.HoldAccountMove(ctx, amRequest, time.Now().Add(time.Hour), allowed)
		}, same("the hold", everyRow(t, db)))
		if got := failEach(t, db, func() error { _, err := r.StopAccountAgents(ctx, amFrom, nil); return err }, func(int) {}); got != 2 {
			t.Errorf("the agents are asked to stop in %d statements", got)
		}
		failEach(t, db, func() error { _, err := r.GetAccountMove(ctx, amFrom); return err }, func(int) {})
		if got := failEach(t, db, func() error {
			_, err := r.MoveAccount(ctx, amRequest, now, allowed, nobodyUsed)
			return err
		}, same("the move", everyRow(t, db))); got < len(accountRows) {
			t.Errorf("the move ran only %d statements", got)
		}
		var mc model.Machine
		if err := db.Where("user_id = ?", amTo).Take(&mc).Error; err != nil || mc.TokenNumber != 4 || mc.Enabled {
			t.Errorf("the machine is %+v: %v, want its token good for the account's number, and off, as it waited for a yes", mc, err)
		}
		// Undone each time, so every one of its statements has its turn to fail.
		undone := errors.New("undone")
		failEach(t, db, func() error {
			err := db.Transaction(func(tx *gorm.DB) error {
				return cmp.Or(joinRollups(tx, "hourly_telemetries", amFrom, amFrom, amTo), joinRollups(tx, hourlyTaskLatencies, amFrom, amFrom, amTo), undone)
			})
			if errors.Is(err, undone) {
				return nil
			}
			return err
		}, func(int) {})
		failEach(t, db, func() error { return r.(*repository).settleMoves(ctx, amFrom) }, func(int) {})
		for _, m := range followingRows {
			if from, to := accountRowsOf(db, m, amFrom), accountRowsOf(db, m, amTo); from != 0 || to != 1 {
				t.Errorf("%s: %d rows are left and %d followed, want each once", modelName(m), from, to)
			}
		}
	})
}

// What asks whether an account is moving says so when it cannot know, and does
// nothing.
func TestMoveAccount_WhatAsksBesideIt(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		busy := time.Now().Add(time.Hour)
		failEach(t, db, func() error {
			return r.RecordAccountExport(ctx, model.AccountExport{ID: 90, UserID: amTo, CreatedAt: time.Now(), BusyUntil: &busy})
		}, func(n int) {
			if kept := countRows(db, &model.AccountExport{}, "id = ?", 90); kept != 0 {
				t.Errorf("statement %d failed, and the export is kept", n)
			}
		})
		failEach(t, db, func() error { return r.EndAccountExport(ctx, 90) }, func(int) {})
		if over := countRows(db, &model.AccountExport{}, "id = ? AND busy_until IS NULL", 90); over != 1 {
			t.Error("an export that has ended keeps its account from moving")
		}
		failEach(t, db, func() error {
			_, _, err := r.ReplaceSession(ctx, 91, "a", model.Session{ID: 92, UserID: amTo})
			return err
		}, func(int) {})
	})
}

// What both accounts counted of one workspace in the same hour is one sum.
func TestMoveAccount_AddsLatenciesBothHave(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		row := func(userID int64) model.TaskLatencyRollup {
			return model.TaskLatencyRollup{PeriodStart: 3600, UserID: userID, WorkspaceID: 95, Metric: 1, Count: 2, Sum: 10, Min: 4, Max: 6}
		}
		there := row(amTo)
		if err := db.Table(hourlyTaskLatencies).Create(&there).Error; err != nil {
			t.Fatal(err)
		}
		if err := addTaskLatencyRollups(db, hourlyTaskLatencies, []model.TaskLatencyRollup{row(amFrom)}, amTo); err != nil {
			t.Fatal(err)
		}
		var got model.TaskLatencyRollup
		if err := db.Table(hourlyTaskLatencies).Where("user_id = ? AND workspace_id = ?", amTo, 95).Take(&got).Error; err != nil || got.Count != 4 || got.Sum != 20 {
			t.Errorf("the sum is %+v: %v", got, err)
		}
	})
}

func TestMoveAccount_AnswersWhatAChecksSays(t *testing.T) {
	db, _ := crudDB(t)
	migrateAll(t, db)
	r := keptByAddOn(t, db)
	now := time.Now().UTC()
	mustCreate(t, db, &model.User{ID: amFrom, Email: "a"}, &model.User{ID: amTo, Email: "b"},
		&model.Workspace{ID: 60, UserID: amFrom, Name: model.SupervisorWorkspaceName},
		&model.Workspace{ID: 61, UserID: amTo, Name: model.SupervisorWorkspaceName, CreatedAt: now, UpdatedAt: now})
	holdMove(t, r)
	no := errors.New("no")
	if _, err := r.MoveAccount(context.Background(), amRequest, now, func(*gorm.DB) error { return no }, nobodyUsed); !errors.Is(err, no) {
		t.Errorf("the check's: %v", err)
	}
	if _, err := r.MoveAccount(context.Background(), amRequest, now, allowed, func(Tx, int64) (bool, error) { return false, no }); !errors.Is(err, no) {
		t.Errorf("an add-on's: %v", err)
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if _, err := r.FollowAccountMove(stopped, amFrom); !errors.Is(err, context.Canceled) {
		t.Errorf("with the server stopping: %v", err)
	}
}

// Why a move failed is there until the account's next one, whoever else moves.
func TestHoldAccountMove_LeavesWhyAnotherFailed(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		holdMove(t, r)
		if err := r.ReleaseAccountMove(ctx, amFrom, "run", "an agent did not stop"); err != nil {
			t.Fatal(err)
		}
		other := amRequest
		other.UserID = amOther
		if err := r.HoldAccountMove(ctx, other, time.Now().Add(time.Minute), allowed); err != nil {
			t.Fatalf("another account's move to the same one: %v", err)
		}
		if m, err := r.GetAccountMove(ctx, amFrom); err != nil || m.Failed != "an agent did not stop" {
			t.Errorf("the first one's reason is %q: %v", m.Failed, err)
		}
		if err := r.ReleaseAccountMove(ctx, amOther, "run", ""); err != nil {
			t.Fatal(err)
		}
		holdMove(t, r)
		if m, err := r.GetAccountMove(ctx, amFrom); err != nil || m.Failed != "" {
			t.Errorf("once it is tried again it says %q: %v", m.Failed, err)
		}
	})
}

// Somebody else may work on the account, whose browser a row does not name.
func TestMoveAccount_ForgetsTheBrowsersOfOthers(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		holdMove(t, r)
		req := amRequest
		req.OnePerson = false
		failEach(t, db, func() error {
			_, err := r.MoveAccount(context.Background(), req, time.Now(), allowed, nobodyUsed)
			return err
		}, func(int) {})
		if n := countRows(db, &model.PushSubscription{}, "user_id IN ?", []int64{amFrom, amTo}); n != 0 {
			t.Errorf("%d browsers are still told", n)
		}
	})
}

// Who may is asked once all has moved, so that the rows that say it are held for
// a moment only, and a transaction that another got in the way of begins again.
func TestMoveAccount_AsksLastAndBeginsAgain(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		holdMove(t, r)
		asked := 0
		clash := func(tx *gorm.DB) error {
			asked++
			if here := accountRowsOf(tx, &model.Workspace{}, amFrom); here != 0 {
				t.Errorf("asked while %d workspaces are still there", here)
			}
			return &pgconn.PgError{Code: map[bool]string{true: "40P01", false: "55P03"}[asked%2 == 0]}
		}
		if _, err := r.MoveAccount(context.Background(), amRequest, time.Now(), clash, nobodyUsed); !clashed(err) && !heldByAnother(err) || asked != moveAttempts {
			t.Errorf("asked %d times: %v", asked, err)
		}
		if here := accountRowsOf(db, &model.Workspace{}, amFrom); here == 0 {
			t.Error("the workspaces have moved")
		}
		asked = 0
		if _, err := r.MoveAccount(context.Background(), amRequest, time.Now(), func(tx *gorm.DB) error {
			if asked == 2 {
				return nil
			}
			return clash(tx)
		}, nobodyUsed); err != nil || asked != 2 {
			t.Errorf("begun again %d times: %v", asked, err)
		}
		if here := accountRowsOf(db, &model.Workspace{}, amFrom); here != 0 {
			t.Errorf("%d workspaces stayed", here)
		}
	})
}

// A note's id is made of its account's: what either account writes afterwards
// is another note, and one both wrote is one.
func TestMoveAccount_FilesTheNotesUnderTheOtherAccount(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		note := func(userID int64, text string) int64 {
			id := model.AgentNoteID(userID, text)
			mustCreate(t, db, &model.AgentNote{ID: id, UserID: userID, Text: text})
			return id
		}
		if err := db.Where("user_id = ?", amFrom).Delete(&model.AgentNote{}).Error; err != nil {
			t.Fatal(err)
		}
		mine, both := note(amFrom, "mine"), note(amFrom, "both")
		note(amTo, "both")
		mustCreate(t, db, &model.Task{ID: 11, UserID: amFrom, WorkspaceID: amFrom, AgentNoteID: mine}, &model.Task{ID: 12, UserID: amFrom, WorkspaceID: amFrom, AgentNoteID: both},
			&model.Task{ID: 13, UserID: amFrom, WorkspaceID: amFrom, AgentNoteID: 99})
		holdMove(t, r)
		if _, err := r.MoveAccount(context.Background(), amRequest, time.Now(), allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		var got []int64
		db.Model(&model.Task{}).Where("id IN ?", []int64{11, 12, 13}).Order("id").Pluck("agent_note_id", &got)
		if want := []int64{model.AgentNoteID(amTo, "mine"), model.AgentNoteID(amTo, "both"), 99}; !slices.Equal(got, want) {
			t.Errorf("the tasks name the notes %v, want %v", got, want)
		}
		if from, to := accountRowsOf(db, &model.AgentNote{}, amFrom), accountRowsOf(db, &model.AgentNote{}, amTo); from != 0 || to != 2 {
			t.Errorf("%d notes stayed and %d are there, want 0 and 2", from, to)
		}
	})
}

// A sync knows whose folders it pushed last until it has pushed under its new
// account, also when it moved twice.
func TestMoveAccount_ASyncKnowsTheAccountItPushedFor(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		if err := db.Model(&model.WorkspaceGitSync{}).Where("user_id = ?", amFrom).UpdateColumn("former_user_id", 5).Error; err != nil {
			t.Fatal(err)
		}
		holdMove(t, r)
		if _, err := r.MoveAccount(ctx, amRequest, time.Now(), allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		read := func() (row model.WorkspaceGitSync) {
			t.Helper()
			if err := db.Where("user_id = ?", amTo).Take(&row).Error; err != nil {
				t.Fatal(err)
			}
			return row
		}
		row := read()
		if row.FormerUserID != 5 {
			t.Errorf("moved twice, it pushed last for %d, want 5", row.FormerUserID)
		}
		before := row
		before.UserID, before.LastError = amFrom, ""
		failed := row
		failed.LastError = "no"
		for _, push := range []model.WorkspaceGitSync{before, failed} {
			if err := r.RecordWorkspaceGitSync(ctx, push); err != nil || read().FormerUserID != 5 {
				t.Errorf("a push begun before the move, or one that failed, forgets it: %v", err)
			}
		}
		row.LastError = ""
		if err := r.RecordWorkspaceGitSync(ctx, row); err != nil || read().FormerUserID != 0 {
			t.Errorf("after a push it still names %d: %v", read().FormerUserID, err)
		}
	})
}

// A file of an import that is fetched, and a workspace's new id, while the
// messages are still on their way.
func TestMoveAccount_WhatHappensWhileTheRestFollows(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx, now := context.Background(), time.Now().UTC()
		const msg, file = int64(21), int64(22)
		if err := db.Where("1 = 1").Delete(&model.WorkspaceIDReset{}).Error; err != nil {
			t.Fatal(err)
		}
		mustCreate(t, db, &model.Task{ID: 20, UserID: amFrom, WorkspaceID: amFrom}, &model.Message{ID: msg, UserID: amFrom, TaskID: 20, ByWorkspaceID: amFrom},
			&model.AccountImportFile{ID: file, UserID: amFrom, TaskID: 20, MessageID: msg, Status: model.AccountImportFileWaiting, Attempts: 1},
			&model.DeletedFile{Store: "attachments", StorageKey: "k", CreatedAt: now.Add(time.Hour)})
		holdMove(t, r)
		if _, err := r.MoveAccount(ctx, amRequest, now, allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		var f model.AccountImportFile
		if err := db.Where("id = ?", file).Take(&f).Error; err != nil {
			t.Fatal(err)
		}
		if err := r.AddImportedFile(ctx, ImportedFile{File: f, Store: "attachments", Key: "k", Attachment: []byte(`{"id":"x"}`)}, now); err != nil {
			t.Errorf("a file that is fetched meanwhile: %v", err)
		}
		if _, err := r.ResetWorkspaceID(ctx, amFrom, 4242, amTo); err != nil {
			t.Fatalf("a new id for the workspace: %v", err)
		}
		if n := countRows(db, &model.Message{}, "id = ? AND by_workspace_id = ?", msg, 4242); n != 1 {
			t.Error("what its agent wrote names the id it had")
		}
	})
}

func TestMoveAccount_SkillTitlesAcrossBatches(t *testing.T) {
	forEachAccountMoveDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		mustCreate(t, db, &model.Skill{ID: 1, UserID: amFrom, Name: "release", Description: "/release " + strings.Repeat("界", 1015)}, &model.Skill{ID: 2, UserID: amTo, Name: "release"})
		tasks := make([]model.Task, 257)
		for i := range tasks {
			tasks[i] = model.Task{ID: int64(i + 1), UserID: amFrom, WorkspaceID: amFrom, Status: "notstarted", Title: "/release 1.5"}
		}
		tasks[256].Title = "/release " + strings.Repeat("界", 246)
		if err := db.CreateInBatches(tasks, 20).Error; err != nil {
			t.Fatal(err)
		}
		for _, m := range []any{&model.EventTrigger{}, &model.WorkflowStep{}} {
			if err := db.Model(m).Where("workspace_id = ?", amFrom).UpdateColumn("title", "skill://release").Error; err != nil {
				t.Fatal(err)
			}
		}
		holdMove(t, r)
		if _, err := r.MoveAccount(context.Background(), amRequest, time.Now(), allowed, nobodyUsed); err != nil {
			t.Fatal(err)
		}
		for id, want := range map[int]string{1: "/release-2 1.5", 257: "/release-2 " + strings.Repeat("界", 244)} {
			var task model.Task
			if err := db.Take(&task, id).Error; err != nil || task.Title != want {
				t.Errorf("task %d title %q, want %q: %v", id, task.Title, want, err)
			}
		}
		var moved model.Skill
		if err := db.Take(&moved, 1).Error; err != nil || moved.Description != "/release-2 "+strings.Repeat("界", 1013) {
			t.Errorf("a full description is %q: %v", moved.Description, err)
		}
		for _, m := range []any{&model.EventTrigger{}, &model.WorkflowStep{}} {
			if countRows(db, m, "workspace_id = ? AND title = ?", amFrom, "skill://release-2") != 1 {
				t.Errorf("%T title unchanged", m)
			}
		}
	})
}
