// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// allRows are the rows of every core table and of the accounts', as text, by
// table: all of them, or those with one of values in them.
func allRows(t *testing.T, db *gorm.DB, values ...string) map[string][]string {
	t.Helper()
	tables := []string{addontest.AccountsTable}
	for _, m := range model.Migrated() {
		s := &gorm.Statement{DB: db}
		if err := s.Parse(m); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, s.Schema.Table)
	}
	out := map[string][]string{}
	for _, table := range tables {
		var found []map[string]any
		if err := db.Table(table).Find(&found).Error; err != nil {
			t.Fatal(err)
		}
		for _, row := range found {
			named := len(values) == 0
			for _, v := range row {
				named = named || slices.Contains(values, fmt.Sprint(v))
			}
			if named {
				out[table] = append(out[table], fmt.Sprint(row))
			}
		}
		slices.Sort(out[table])
	}
	return out
}

func sameRows(t *testing.T, what string, got, want map[string][]string) {
	t.Helper()
	for _, table := range slices.Sorted(maps.Keys(want)) {
		if !slices.Equal(got[table], want[table]) {
			t.Errorf("%s: %s holds\n%v\nwant\n%v", what, table, got[table], want[table])
		}
	}
	for table := range got {
		if _, ok := want[table]; !ok {
			t.Errorf("%s: %s holds %v, want nothing", what, table, got[table])
		}
	}
}

// seedTwo is delUser and delOther, each with a row in every table, and no file
// left to remove.
func seedTwo(t *testing.T, db *gorm.DB) {
	t.Helper()
	migrateAll(t, db)
	seedAccount(t, db, delUser, "a")
	seedAccount(t, db, delOther, "b")
	if err := errors.Join(db.Model(&model.Session{}).Where("1 = 1").Update("status", "running").Error,
		db.Where("1 = 1").Delete(&model.DeletedFile{}).Error); err != nil {
		t.Fatal(err)
	}
}

func TestEmptyAccount(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		seedTwo(t, db)
		other := allRows(t, db, fmt.Sprint(delOther), "b")
		account, _ := userRow(t, db, delUser)
		at := dbT0.Add(time.Hour)

		// The look changes nothing, and counts what emptying then deletes.
		counted, err := r.CountAccountData(ctx, delUser)
		if err != nil {
			t.Fatal(err)
		}
		before := allRows(t, db)
		if again, err := r.CountAccountData(ctx, delUser); err != nil || !maps.Equal(again, counted) {
			t.Errorf("counted again: %v, %v", again, err)
		}
		sameRows(t, "counted", allRows(t, db), before)
		held := allRows(t, db)

		gone, err := r.EmptyAccount(ctx, delUser, at, due)
		if err != nil {
			t.Fatal(err)
		}
		sameRows(t, "the other account", allRows(t, db, fmt.Sprint(delOther), "b"), other)
		if after, _ := userRow(t, db, delUser); fmt.Sprint(after) != fmt.Sprint(account) {
			t.Errorf("the account's row changed: %+v, was %+v", after, account)
		}
		_, kept := tablesCleared(t, db)
		want := slices.Collect(maps.Keys(notTheAccounts))
		want = append(want, "AccountSetting", "AccountExport", "AgentTokenNumber", "AccountLeaver", "MailingDelivery")
		slices.Sort(want)
		slices.Sort(kept)
		if !slices.Equal(kept, want) {
			t.Errorf("an emptied account keeps %v, want %v", kept, want)
		}
		if got := filesLeft(t, r); !slices.Equal(got, []string{"attachments a", "hooks a", "pano a", "skills a"}) {
			t.Errorf("files to remove: %v", got)
		}
		if !slices.Equal(gone.MachineIDs, []int64{delUser}) || !slices.Equal(gone.WorkspaceIDs, []int64{delUser}) ||
			!slices.Equal(gone.Sessions, []model.MachineSession{{MachineID: delUser, ID: delUser}}) || gone.GitLab == nil {
			t.Errorf("left to undo: %+v", gone)
		}
		// Every row that went was counted, by its table.
		left := allRows(t, db)
		went := map[string]int64{"files": counted["files"]}
		for table, rows := range held {
			if n := len(rows) - len(left[table]); n > 0 {
				went[table] = int64(n)
			}
		}
		if !maps.Equal(counted, went) || counted["files"] < 1 {
			t.Errorf("counted %v, and %v went", counted, went)
		}
		if len(gone.SlackLinks) != 1 || !maps.Equal(gone.Counts, counted) {
			t.Errorf("its Slack links %+v, and counted %v, want %v", gone.SlackLinks, gone.Counts, counted)
		}
		if left, err := r.CountAccountData(ctx, delUser); err != nil || len(left) != 0 {
			t.Errorf("left after: %v, %v", left, err)
		}

		// Again, nothing more goes.
		before = allRows(t, db)
		gone, err = r.EmptyAccount(ctx, delUser, at.Add(time.Hour), due)
		if err != nil || len(gone.MachineIDs)+len(gone.WorkspaceIDs)+len(gone.Sessions) != 0 || gone.GitLab != nil {
			t.Errorf("emptied again: %+v, %v", gone, err)
		}
		sameRows(t, "emptied again", allRows(t, db), before)

		// Neither an account that is not there nor a deleted one is emptied.
		if err := r.DeleteAccount(ctx, delOther, at); err != nil {
			t.Fatal(err)
		}
		before = allRows(t, db)
		for _, id := range []int64{delOther, 999} {
			if _, err := r.CountAccountData(ctx, id); !errors.Is(err, ErrNotFound) {
				t.Errorf("counted %d: %v", id, err)
			}
			if _, err := r.EmptyAccount(ctx, id, at, due); !errors.Is(err, ErrNotFound) {
				t.Errorf("emptied %d: %v", id, err)
			}
		}
		sameRows(t, "refused", allRows(t, db), before)
	})
}

// Add-ons hear of an emptied account by AccountEmptied, never AccountDeleted,
// beside the hooks of what goes; one that refuses undoes it all.
func TestEmptyAccount_Hooks(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		seedTwo(t, db)
		var seen []string
		var refuse error
		heard := func(hook string, userID int64) error {
			seen = append(seen, fmt.Sprintf("%s %d", hook, userID))
			return nil
		}
		SetHooks([]addon.Hooks{{
			WorkspaceDeleting: func(_ *gorm.DB, _, userID int64, _ time.Time) error { return heard("workspace", userID) },
			AccountDeleted:    func(_ *gorm.DB, userID int64, _ time.Time) error { return heard("deleted", userID) },
			AccountEmptied: func(_ *gorm.DB, userID int64, at time.Time) error {
				if !at.Equal(dbT0) {
					t.Errorf("emptied at %v", at)
				}
				return errors.Join(heard("emptied", userID), refuse)
			},
		}})
		t.Cleanup(func() { SetHooks(nil) })

		before := allRows(t, db)
		refuse = errors.New("not now")
		if _, err := r.EmptyAccount(ctx, delUser, dbT0, due); !errors.Is(err, refuse) {
			t.Fatalf("a refusing hook: %v", err)
		}
		sameRows(t, "refused by a hook", allRows(t, db), before)

		refuse, seen = nil, nil
		if _, err := r.EmptyAccount(ctx, delUser, dbT0, due); err != nil {
			t.Fatal(err)
		}
		// As an add-on that builds others in is given them.
		if err := Hooks().AccountEmptied(db, delOther, dbT0); err != nil || seen[len(seen)-1] != fmt.Sprintf("emptied %d", delOther) {
			t.Errorf("passed on: %v, %q", err, seen)
		}
		seen = seen[:len(seen)-1]
		if want := []string{"workspace 1000", "emptied 1000"}; !slices.Equal(seen, want) {
			t.Errorf("the hooks heard %q, want %q", seen, want)
		}
	})
}

// due is an account that is still to be emptied.
func due(*gorm.DB) error { return nil }

// The check runs first, in the change itself: one that says no keeps everything.
func TestEmptyAccount_NoLongerDue(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		seedTwo(t, db)
		before := allRows(t, db)
		reopened := errors.New("opened again")
		var tasks int64
		_, err := r.EmptyAccount(ctx, delUser, dbT0, func(tx *gorm.DB) error {
			// What it writes goes back with the rest.
			if err := tx.Model(&model.Task{}).Where("user_id = ?", delUser).Update("title", "locked").Error; err != nil {
				return err
			}
			if err := tx.Model(&model.Task{}).Where("user_id = ?", delUser).Count(&tasks).Error; err != nil {
				return err
			}
			return reopened
		})
		if !errors.Is(err, reopened) || tasks != 1 {
			t.Errorf("answered %v, with %d tasks still there", err, tasks)
		}
		sameRows(t, "no longer due", allRows(t, db), before)
	})
}

// The look only reads, so it goes on beside a write, rather than holding every
// other one up.
func TestCountAccountData_BesideAWrite(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		seedTwo(t, db)
		writing := db.Begin()
		defer writing.Rollback()
		if err := writing.Model(&model.Task{}).Where("user_id = ?", delOther).Update("title", "being written").Error; err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		if counts, err := r.CountAccountData(context.Background(), delUser); err != nil || counts["tasks"] != 1 {
			t.Errorf("counted %v, %v", counts, err)
		}
		if took := time.Since(started); took > 4*time.Second {
			t.Errorf("waited %s for the write", took)
		}
	})
}

// Whichever statement fails, the look and the emptying answer with it, and
// nothing is gone.
func TestEmptyAccount_AFailingStatement(t *testing.T) {
	forEachKept(t, func(t *testing.T, db *gorm.DB, r Repository) {
		ctx := context.Background()
		seedTwo(t, db)
		before := allRows(t, db)
		broken := errors.New("broken")
		var left atomic.Int64
		fail := func(tx *gorm.DB) {
			// A dry run is a subquery being written, not a statement.
			if !tx.DryRun && left.Add(-1) == 0 {
				_ = tx.AddError(broken)
			}
		}
		if err := errors.Join(
			db.Callback().Query().Before("gorm:query").Register("test:fail", fail),
			db.Callback().Row().Before("gorm:row").Register("test:fail", fail),
			db.Callback().Delete().Before("gorm:delete").Register("test:fail", fail),
		); err != nil {
			t.Fatal(err)
		}
		// Each call fails at its nth statement, until none is left to fail.
		each := func(what string, call func() error) {
			for n := int64(1); ; n++ {
				left.Store(n)
				err := call()
				reached := left.Load() <= 0
				left.Store(0)
				if !reached {
					if err != nil {
						t.Fatalf("%s: %v", what, err)
					}
					return
				}
				if err == nil {
					t.Fatalf("%s, statement %d failed and was not told of", what, n)
				}
				if !errors.Is(err, broken) {
					t.Fatalf("%s, statement %d: %v", what, n, err)
				}
				sameRows(t, fmt.Sprintf("%s, statement %d failed", what, n), allRows(t, db), before)
			}
		}
		each("counting", func() error { _, err := r.CountAccountData(ctx, delUser); return err })
		each("emptying", func() error { _, err := r.EmptyAccount(ctx, delUser, dbT0, due); return err })
	})
}
