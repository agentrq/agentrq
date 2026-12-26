// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// execAll runs each statement, or fails the test.
func execAll(t *testing.T, db *gorm.DB, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// indexSQL counts the statements that touch an index or lock a table from
// here on.
func indexSQL(t *testing.T, db *gorm.DB) *[]string {
	t.Helper()
	var ran []string
	err := db.Callback().Raw().Before("gorm:raw").Register("test:index-sql", func(tx *gorm.DB) {
		if s := tx.Statement.SQL.String(); strings.Contains(s, "INDEX") || strings.Contains(s, "LOCK") {
			ran = append(ran, s)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return &ran
}

// eventNames are the events as "id:account:name", by id.
func eventNames(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var rows []model.Event
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range rows {
		got = append(got, fmt.Sprintf("%d:%d:%s", e.ID, e.UserID, e.Name))
	}
	return got
}

func wantNameIndexes(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, x := range nameIndexes {
		if made, err := x.made(db); err != nil || !made {
			t.Errorf("%s as the model has it = %v, %v", x.name, made, err)
		}
	}
}

// nameTables makes the two tables, with their indexes.
func nameTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.Event{}, &model.Workflow{}); err != nil {
		t.Fatal(err)
	}
}

// firstForm gives the two indexes the form they were first made in.
var firstForm = []string{
	"DROP INDEX idx_events_name_user_id",
	"CREATE UNIQUE INDEX idx_events_name_user_id ON events (name)",
	"DROP INDEX idx_workflows_name_user_id",
	"CREATE UNIQUE INDEX idx_workflows_name_user_id ON workflows (name)",
}

// An index that is there is not touched, and a table that is not there yet is
// left to AutoMigrate, whose index is the one looked for.
func TestMakeNameIndexesLeavesWhatIsThere(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		ran := indexSQL(t, db)
		if err := MakeNameIndexes(db); err != nil || len(*ran) != 0 {
			t.Fatalf("without the tables: %v, ran %q", err, *ran)
		}
		nameTables(t, db)
		wantNameIndexes(t, db)
		*ran = nil
		if err := MakeNameIndexes(db); err != nil || len(*ran) != 0 {
			t.Errorf("with the indexes there: %v, ran %q", err, *ran)
		}
	})
}

// Over the name alone, in the other order, not unique, or not there: each is
// made as the model has it.
func TestMakeNameIndexesMakesTheOthers(t *testing.T) {
	for name, statements := range map[string][]string{
		"first form":  firstForm,
		"missing":     {"DROP INDEX idx_events_name_user_id", "DROP INDEX idx_workflows_name_user_id"},
		"other order": {"DROP INDEX idx_events_name_user_id", "CREATE UNIQUE INDEX idx_events_name_user_id ON events (user_id, name)"},
		"not unique":  {"DROP INDEX idx_events_name_user_id", "CREATE INDEX idx_events_name_user_id ON events (name, user_id)"},
	} {
		t.Run(name, func(t *testing.T) {
			forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
				nameTables(t, db)
				execAll(t, db, statements...)
				if err := MakeNameIndexes(db); err != nil {
					t.Fatal(err)
				}
				wantNameIndexes(t, db)
				mustCreate(t, db, &model.Event{ID: 1, UserID: 5, Name: "deploy"}, &model.Event{ID: 2, UserID: 6, Name: "deploy"})
				if err := db.Create(&model.Event{ID: 3, UserID: 5, Name: "deploy"}).Error; !errors.Is(err, gorm.ErrDuplicatedKey) {
					t.Errorf("a second row of one name = %v, want it refused", err)
				}
			})
		})
	}
}

// Rows that took one name while the index was away do not stop the start: the
// oldest keeps it, and the others get names that are free and valid.
func TestMakeNameIndexesNumbersSecondNames(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, r Repository) {
		nameTables(t, db)
		execAll(t, db, "DROP INDEX idx_events_name_user_id", "DROP INDEX idx_workflows_name_user_id")
		long := strings.Repeat("a", 129)
		event := func(id, user int64, name string) *model.Event {
			return &model.Event{ID: id, UserID: user, Name: name, PayloadGuidelines: fmt.Sprint("of ", id)}
		}
		mustCreate(t, db,
			event(14, 5, "deploy"), event(11, 5, "deploy"), event(12, 5, "deploy"), event(13, 5, "deploy_2"),
			event(21, 6, "deploy"), event(31, 5, long), event(32, 5, long),
			&model.Workflow{ID: 41, UserID: 5, Name: "release"}, &model.Workflow{ID: 42, UserID: 5, Name: "release"},
		)
		var said bytes.Buffer
		capture(t, &said)
		for range 2 {
			if err := MakeNameIndexes(db); err != nil {
				t.Fatal(err)
			}
		}
		want := []string{"11:5:deploy", "12:5:deploy_3", "13:5:deploy_2", "14:5:deploy_4", "21:6:deploy", "31:5:" + long, "32:5:" + long[:127] + "_2"}
		if got := eventNames(t, db); !slices.Equal(got, want) {
			t.Errorf("events = %q, want %q", got, want)
		}
		if n := countRows(db, &model.Workflow{}, "id = 42 AND name = 'release_2'"); n != 1 {
			t.Error("the second workflow is not release_2")
		}
		wantNameIndexes(t, db)
		if e, err := r.GetEventByName(t.Context(), "deploy", 5); err != nil || e.ID != 11 || e.PayloadGuidelines != "of 11" {
			t.Errorf("the event agents reach by the name = %+v, %v, want 11", e, err)
		}
		if n := strings.Count(said.String(), "renamed"); n != 4 {
			t.Errorf("told of %d renames, want 4:\n%s", n, said.String())
		}
	})
}

// A start that fails at any statement leaves everything as it was, tells of no
// rename, and the next one makes the index.
func TestMakeNameIndexesIsAllOrNothing(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		nameTables(t, db)
		execAll(t, db, "DROP INDEX idx_events_name_user_id")
		mustCreate(t, db, &model.Event{ID: 1, UserID: 5, Name: "deploy"}, &model.Event{ID: 2, UserID: 5, Name: "deploy"})
		before := eventNames(t, db)
		count, failAt := 0, 0
		fail := func(tx *gorm.DB) {
			s := tx.Statement.SQL.String()
			if failAt == 0 || strings.Contains(s, "sqlite_master") || strings.Contains(s, "information_schema") {
				return // GORM takes a failed look for a table for none.
			}
			if count++; count == failAt {
				_ = tx.AddError(errInjected)
			}
		}
		cb := db.Callback()
		if err := errors.Join(cb.Query().Before("gorm:query").Register("test:nth", fail), cb.Update().Before("gorm:update").Register("test:nth", fail),
			cb.Row().Before("gorm:row").Register("test:nth", fail), cb.Raw().Before("gorm:raw").Register("test:nth", fail)); err != nil {
			t.Fatal(err)
		}
		var said bytes.Buffer
		capture(t, &said)
		n := 1
		for ; ; n++ {
			count, failAt = 0, n
			err := MakeNameIndexes(db)
			failAt = 0
			if err == nil {
				break
			}
			if !errors.Is(err, errInjected) || !strings.Contains(err.Error(), "idx_") {
				t.Fatalf("statement %d: %v, want the injected failure, naming the index", n, err)
			}
			// The workflows are looked at once the events are done.
			if made, _ := nameIndexes[0].made(db); !made && (!slices.Equal(eventNames(t, db), before) || said.Len() > 0) {
				t.Fatalf("statement %d failed and left %q, told %q", n, eventNames(t, db), said.String())
			}
		}
		if n < 9 {
			t.Errorf("only %d statements were failed", n-1)
		}
		wantNameIndexes(t, db)
		if got := eventNames(t, db); !slices.Equal(got, []string{"1:5:deploy", "2:5:deploy_2"}) {
			t.Errorf("events = %q", got)
		}
	})
}

// ownPragmas are a SQLite DSN's when the operator wrote their own, which the
// app leaves as they are: a transaction then starts as a reader.
const ownPragmas = "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"

// secondServer is another server's connection to db's database, opened as the
// app opens it.
func secondServer(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if db.Dialector.Name() == "postgres" {
		return openSharedDB(t, postgres.Open(db.Dialector.(*postgres.Dialector).DSN))
	}
	return sqliteServer(t, db, ownPragmas+"&_txlock=immediate")
}

// sqliteServer is another connection to db's SQLite file, with params.
func sqliteServer(t *testing.T, db *gorm.DB, params string) *gorm.DB {
	t.Helper()
	var file string
	if err := db.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&file).Error; err != nil {
		t.Fatal(err)
	}
	return openSharedDB(t, sqlite.Open("file:"+filepath.ToSlash(file)+params))
}

// A server that starts while another makes an index waits, and then finds it
// made: it neither fails nor makes it again.
func TestMakeNameIndexesOfTwoServersAtOnce(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		nameTables(t, db)
		execAll(t, db, firstForm...)
		first, second := secondServer(t, db), secondServer(t, db)
		ran := indexSQL(t, second)
		done := make(chan error, 1)
		err := first.Transaction(func(tx *gorm.DB) error {
			// The write that makes SQLite's transaction the one that writes.
			if err := MakeNameIndexes(tx); err != nil {
				return err
			}
			go func() { done <- MakeNameIndexes(second) }()
			select {
			case err := <-done:
				t.Errorf("the second did not wait: %v", err)
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("the second server: %v", err)
		}
		for _, s := range *ran {
			if !strings.HasPrefix(s, "LOCK TABLE") {
				t.Errorf("the second server ran %q", s)
			}
		}
		wantNameIndexes(t, db)
	})
}

// A row of a taken name that another server is still writing as the index is
// made is waited for and numbered, not found by the index, which would stop
// the start.
func TestMakeNameIndexesWaitsForARowBeingWritten(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		waitsForARowBeingWritten(t, db, secondServer(t, db))
	})
}

// So does a start whose SQLite transaction begins as a reader: it asks for
// the write lock before it reads, or it could not have it at all.
func TestMakeNameIndexesWaitsOnAnOperatorsSQLiteDSN(t *testing.T) {
	forEachDB(t, func(t *testing.T, db *gorm.DB, _ Repository) {
		if db.Dialector.Name() != "sqlite" {
			t.Skip("Postgres has no such DSN")
		}
		waitsForARowBeingWritten(t, db, sqliteServer(t, db, ownPragmas))
	})
}

// waitsForARowBeingWritten starts starting while another server writes a
// second event of one name.
func waitsForARowBeingWritten(t *testing.T, db, starting *gorm.DB) {
	t.Helper()
	nameTables(t, db)
	execAll(t, db, "DROP INDEX idx_events_name_user_id")
	mustCreate(t, db, &model.Event{ID: 1, UserID: 5, Name: "deploy"})
	serving := secondServer(t, db)
	done := make(chan error, 1)
	err := serving.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&model.Event{ID: 2, UserID: 5, Name: "deploy"}).Error; err != nil {
			return err
		}
		go func() { done <- MakeNameIndexes(starting) }()
		time.Sleep(300 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("the starting server: %v", err)
	}
	if got := eventNames(t, db); !slices.Equal(got, []string{"1:5:deploy", "2:5:deploy_2"}) {
		t.Errorf("events = %q", got)
	}
	wantNameIndexes(t, db)
}
