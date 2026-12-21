// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// An import writes every row in one transaction, or none. These run on
// SQLite, and on Postgres too when AGENTRQ_TEST_POSTGRES_DSN names a
// throwaway database: their tables are dropped and recreated.

var accountImportTables = []any{&model.User{}, &model.Workspace{}, &model.Task{}, &model.Message{}, &model.Memory{}, &model.Preset{}, &model.PanoDoc{}, &model.AccountSetting{}, &model.TaskStateTransition{}, &model.AccountImport{}}

type accountImportDB struct {
	name string
	db   *gorm.DB
}

func accountImportDBs(t *testing.T) []accountImportDB {
	t.Helper()
	quiet := func() *gorm.Config {
		return &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)}
	}
	dbs := []accountImportDB{{name: "sqlite", db: openAccountImportDB(t, sqliteFile(t), quiet())}}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		dbs = append(dbs, accountImportDB{name: "postgres", db: openAccountImportDB(t, postgres.Open(dsn), quiet())})
	} else {
		t.Log("AGENTRQ_TEST_POSTGRES_DSN is not set; running on SQLite only")
	}
	return dbs
}

// sqliteFile is a database of the test's own, on disk, so every connection
// of the pool opens the same one.
func sqliteFile(t *testing.T) gorm.Dialector {
	return sqlite.Open("file:" + filepath.Join(t.TempDir(), "import.db"))
}

func openAccountImportDB(t *testing.T, d gorm.Dialector, cfg *gorm.Config) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, cfg)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.Migrator().DropTable(accountImportTables...); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	if err := db.AutoMigrate(accountImportTables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

const (
	aiUser  int64 = 501
	aiOther int64 = 502
)

// seedAccountImport gives aiUser an old supervisor, a newer one, an archived
// one, a plain workspace, and presets, memories and settings in each; and
// aiOther the same supervisor's things, which are never aiUser's.
func seedAccountImport(t *testing.T, db *gorm.DB) {
	t.Helper()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	archived := at
	rows := []any{
		&[]model.User{{ID: aiUser, Email: "a@example.com"}, {ID: aiOther, Email: "b@example.com"}},
		&[]model.Workspace{
			{ID: 10, UserID: aiUser, Name: "supervisor", CreatedAt: at},
			{ID: 11, UserID: aiUser, Name: "supervisor", CreatedAt: at.Add(time.Hour)},
			{ID: 12, UserID: aiUser, Name: "supervisor", CreatedAt: at.Add(2 * time.Hour), ArchivedAt: &archived},
			{ID: 13, UserID: aiUser, Name: "site", CreatedAt: at},
			{ID: 20, UserID: aiOther, Name: "supervisor", CreatedAt: at.Add(3 * time.Hour)},
		},
		&[]model.Preset{
			{ID: 1, UserID: aiUser, WorkspaceID: 0, Name: "review"},
			{ID: 2, UserID: aiUser, WorkspaceID: 11, Name: "ship"},
			{ID: 3, UserID: aiUser, WorkspaceID: 13, Name: "site-only"},
			{ID: 4, UserID: aiOther, WorkspaceID: 0, Name: "theirs"},
		},
		&[]model.Memory{
			{ID: 1, UserID: aiUser, WorkspaceID: 11, Name: "memory.md", Content: "sup"},
			{ID: 2, UserID: aiUser, WorkspaceID: 13, Name: "memory.md", Content: "site"},
			{ID: 3, UserID: aiOther, WorkspaceID: 20, Name: "memory.md", Content: "theirs"},
		},
		&[]model.AccountSetting{
			{UserID: aiUser, Name: "display", Value: `{"timeFormat":"24h"}`},
			{UserID: aiOther, Name: "display", Value: `{"timeFormat":"12h"}`},
		},
	}
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func TestAccountImportState_ReadsWhereTheSupervisorMerges(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			state, err := New(&mockDB{db: d.db}).AccountImportState(context.Background(), aiUser, AccountImportIDs{})
			if err != nil {
				t.Fatalf("AccountImportState: %v", err)
			}
			if state.Supervisor.ID != 11 {
				t.Errorf("supervisor %d, want the newest one not archived, 11", state.Supervisor.ID)
			}
			var presets []string
			for _, p := range state.Presets {
				presets = append(presets, fmt.Sprintf("%d/%s", p.WorkspaceID, p.Name))
			}
			if got := strings.Join(presets, ","); got != "0/review,11/ship,13/site-only" {
				t.Errorf("presets %s, want all the account's", got)
			}
			if len(state.Memories) != 2 || state.Memories[0].Content != "sup" || state.Memories[1].Content != "site" {
				t.Errorf("memories %+v, want all the account's", state.Memories)
			}
			if len(state.Workspaces) != 4 || state.Workspaces[0].ID != 12 || state.Last != nil {
				t.Errorf("workspaces %+v, last %+v: want the account's four, newest first, and no import", state.Workspaces, state.Last)
			}
			if len(state.Settings) != 1 || state.Settings[0].Value != `{"timeFormat":"24h"}` {
				t.Errorf("settings %+v, want the account's", state.Settings)
			}
		})
	}
}

func TestAccountImportState_AnAccountWithNoSupervisor(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			if err := d.db.Create(&model.User{ID: aiUser, Email: "a@example.com"}).Error; err != nil {
				t.Fatal(err)
			}
			state, err := New(&mockDB{db: d.db}).AccountImportState(context.Background(), aiUser, AccountImportIDs{})
			if err != nil {
				t.Fatalf("AccountImportState: %v", err)
			}
			if state.Supervisor.ID != 0 || state.Presets == nil || state.Memories == nil || state.Settings == nil {
				t.Errorf("state %+v, want no supervisor and empty lists", state)
			}
		})
	}
}

// importRows are rows of every kind, more of each than one batch holds.
func importRows(at time.Time) AccountImportRows {
	var rows AccountImportRows
	rows.Workspaces = []model.Workspace{{ID: 1000, UserID: aiUser, Name: strings.Repeat("w", 128), CreatedAt: at, UpdatedAt: at, ClearContextDefault: true}}
	for i := range accountImportBatch + 1 {
		id := int64(2000 + i)
		rows.Tasks = append(rows.Tasks, model.Task{ID: id, UserID: aiUser, WorkspaceID: 1000, Title: strings.Repeat("t", 255), Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: at, UpdatedAt: at})
		rows.Messages = append(rows.Messages, model.Message{ID: 5000 + int64(i), TaskID: id, UserID: aiUser, Sender: "agent", Text: "done", CreatedAt: at})
		rows.Transitions = append(rows.Transitions, model.TaskStateTransition{UserID: aiUser, WorkspaceID: 1000, TaskID: id, ToState: model.TaskStateCompleted, CreatedAt: at})
	}
	rows.Memories = []model.Memory{{ID: 3000, UserID: aiUser, WorkspaceID: 1000, Name: strings.Repeat("m", 29) + ".md", Content: "m", Version: 1}}
	rows.Presets = []model.Preset{{ID: 4000, UserID: aiUser, WorkspaceID: 0, Name: strings.Repeat("p", 64), Body: "b"}}
	rows.PanoDocs = []model.PanoDoc{{ID: 6000, UserID: aiUser, Title: strings.Repeat("d", 200), Markdown: "# d", Excerpt: "# d", Version: 1, ExpiresAt: at.AddDate(1, 0, 0)}}
	rows.Settings = []model.AccountSetting{{UserID: aiUser, Name: "display", Value: `{"timeFormat":"12h"}`, UpdatedAt: at}}
	return rows
}

func TestImportAccount_WritesEveryRowInOneGo(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
			var seen AccountImportState
			err := New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(s AccountImportState) (AccountImportRows, error) {
				seen = s
				return importRows(at), nil
			})
			if err != nil {
				t.Fatalf("ImportAccount: %v", err)
			}
			if seen.Supervisor.ID != 11 || len(seen.Presets) != 3 {
				t.Errorf("plan saw %+v, want the account's state", seen)
			}
			counts := map[string]int64{}
			for name, m := range map[string]any{"workspaces": &model.Workspace{}, "tasks": &model.Task{}, "messages": &model.Message{}, "memories": &model.Memory{}, "presets": &model.Preset{}, "docs": &model.PanoDoc{}} {
				var n int64
				d.db.Model(m).Where("user_id = ? AND id >= 1000", aiUser).Count(&n)
				counts[name] = n
			}
			var history int64
			d.db.Model(&model.TaskStateTransition{}).Where("user_id = ? AND to_state = ?", aiUser, model.TaskStateCompleted).Count(&history)
			if history != accountImportBatch+1 {
				t.Errorf("%d history rows, want one a task", history)
			}
			want := map[string]int64{"workspaces": 1, "tasks": accountImportBatch + 1, "messages": accountImportBatch + 1, "memories": 1, "presets": 1, "docs": 1}
			if fmt.Sprint(counts) != fmt.Sprint(want) {
				t.Errorf("wrote %v, want %v", counts, want)
			}
			var setting model.AccountSetting
			d.db.Where("user_id = ? AND name = ?", aiUser, "display").Take(&setting)
			if setting.Value != `{"timeFormat":"12h"}` {
				t.Errorf("setting %q, want the import's in place of the stored one", setting.Value)
			}
			var ws model.Workspace
			d.db.Take(&ws, 1000)
			if !ws.ClearContextDefault {
				t.Error("the workspace lost its ClearContextDefault")
			}
		})
	}
}

func TestImportAccount_APlanRefusedWritesNothing(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			refused := errors.New("refused")
			err := New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				return AccountImportRows{}, refused
			})
			if !errors.Is(err, refused) {
				t.Fatalf("ImportAccount returned %v, want the plan's error", err)
			}
		})
	}
}

func TestImportAccount_AFailedInsertWritesNothing(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			at := time.Now().UTC()
			err := New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				rows := importRows(at)
				// The account already has preset 1.
				rows.Presets = append(rows.Presets, model.Preset{ID: 1, UserID: aiUser, Name: "again", Body: "b"})
				return rows, nil
			})
			if err == nil {
				t.Fatal("ImportAccount wrote a row with a taken id")
			}
			var n int64
			d.db.Model(&model.Workspace{}).Where("id = ?", 1000).Count(&n)
			if n != 0 {
				t.Error("the workspace was written though a later insert failed")
			}
		})
	}
}

func TestImportAccount_AFailedSettingWritesNothing(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			boom := errors.New("boom")
			name := "fail_account_settings_" + d.name
			err := d.db.Callback().Create().Before("gorm:create").Register(name, func(db *gorm.DB) {
				if db.Statement.Table == "account_settings" {
					_ = db.AddError(boom)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.db.Callback().Create().Remove(name) })
			at := time.Now().UTC()
			err = New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				return importRows(at), nil
			})
			if !errors.Is(err, boom) {
				t.Fatalf("ImportAccount returned %v, want the setting's error", err)
			}
			var n int64
			d.db.Model(&model.Workspace{}).Where("id = ?", 1000).Count(&n)
			if n != 0 {
				t.Error("the workspace was written though the setting failed")
			}
		})
	}
}

func TestImportAccount_NoAccountIsNotFound(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			err := New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				t.Error("planned an import for no account")
				return AccountImportRows{}, nil
			})
			if !errors.Is(err, ErrNotFound) {
				t.Errorf("ImportAccount returned %v, want ErrNotFound", err)
			}
		})
	}
}

// Each read the state is made of fails on its own when its table is gone.
func TestAccountImportState_StopsAtAFailedRead(t *testing.T) {
	for _, gone := range []any{&model.User{}, &model.AccountImport{}, &model.Workspace{}, &model.Preset{}, &model.Memory{}, &model.AccountSetting{}, &model.Task{}, &model.PanoDoc{}} {
		t.Run(fmt.Sprintf("%T", gone), func(t *testing.T) {
			db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			seedAccountImport(t, db)
			if err := db.Migrator().DropTable(gone); err != nil {
				t.Fatal(err)
			}
			repo := New(&mockDB{db: db})
			if _, err := repo.AccountImportState(context.Background(), aiUser, AccountImportIDs{Tasks: []int64{1}, PanoDocs: []int64{1}}); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("AccountImportState returned %v, want the read's error", err)
			}
		})
	}
}

func TestImportAccount_StopsAtAFailedRead(t *testing.T) {
	for _, gone := range []any{&model.User{}, &model.Workspace{}} {
		t.Run(fmt.Sprintf("%T", gone), func(t *testing.T) {
			db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			seedAccountImport(t, db)
			if err := db.Migrator().DropTable(gone); err != nil {
				t.Fatal(err)
			}
			err := New(&mockDB{db: db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				return AccountImportRows{}, nil
			})
			if err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("ImportAccount returned %v, want the read's error", err)
			}
		})
	}
}

func TestImportAccount_NothingToWriteIsNoInsert(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			err := New(&mockDB{db: d.db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
				return AccountImportRows{}, nil
			})
			if err != nil {
				t.Fatalf("ImportAccount: %v", err)
			}
		})
	}
}

func TestAccountImportState_NoAccountIsNotFound(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			if _, err := New(&mockDB{db: d.db}).AccountImportState(context.Background(), aiUser, AccountImportIDs{}); !errors.Is(err, ErrNotFound) {
				t.Errorf("AccountImportState returned %v, want ErrNotFound", err)
			}
		})
	}
}

// The file's task and doc ids some row holds are told apart: the account's,
// with the workspace a task is in, or another's, telling nothing more; and
// the moments the account's tasks among them had subtasks made. Read past
// one batch.
func TestAccountImportState_TellsWhoHoldsTheFilesIDs(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			var tasks []model.Task
			var ids AccountImportIDs
			for i := range accountImportBatch + 2 {
				id := int64(7000 + i)
				tasks = append(tasks, model.Task{ID: id, UserID: aiUser, WorkspaceID: 13, Title: "t", Status: "completed", CreatedAt: at.Add(time.Duration(i) * time.Second)})
				ids.Tasks = append(ids.Tasks, id)
			}
			// The last is another's; two subtasks run under the first.
			tasks[len(tasks)-1].UserID, tasks[len(tasks)-1].WorkspaceID = aiOther, 20
			tasks = append(tasks,
				model.Task{ID: 7900, UserID: aiUser, WorkspaceID: 13, ParentID: 7000, Title: "run", Status: "completed", CreatedAt: at},
				model.Task{ID: 7901, UserID: aiUser, WorkspaceID: 13, ParentID: 7000, Title: "run", Status: "completed", CreatedAt: at.Add(time.Minute)},
			)
			docs := []model.PanoDoc{{ID: 8000, UserID: aiUser, Title: "mine"}, {ID: 8001, UserID: aiOther, Title: "theirs"}}
			ids.Tasks = append(ids.Tasks, 9999)
			ids.PanoDocs = []int64{8000, 8001, 9999}
			for _, r := range []any{&tasks, &docs} {
				if err := d.db.CreateInBatches(r, 50).Error; err != nil {
					t.Fatal(err)
				}
			}
			state, err := New(&mockDB{db: d.db}).AccountImportState(context.Background(), aiUser, ids)
			if err != nil {
				t.Fatalf("AccountImportState: %v", err)
			}
			if len(state.Tasks) != accountImportBatch+2 || state.Tasks[7000] != (AccountImportHeld{Mine: true, WorkspaceID: 13}) ||
				state.Tasks[7000+accountImportBatch+1] != (AccountImportHeld{}) {
				t.Errorf("tasks %d held, %+v and %+v", len(state.Tasks), state.Tasks[7000], state.Tasks[7000+accountImportBatch+1])
			}
			if _, held := state.Tasks[9999]; held {
				t.Error("an id nobody holds is held")
			}
			if len(state.PanoDocs) != 2 || !state.PanoDocs[8000].Mine || state.PanoDocs[8001].Mine || state.PanoDocs[8000].WorkspaceID != 0 {
				t.Errorf("docs %+v", state.PanoDocs)
			}
			if runs := state.Runs[7000]; len(state.Runs) != 1 || len(runs) != 2 || !runs[0].Equal(at) || !runs[1].Equal(at.Add(time.Minute)) {
				t.Errorf("runs %+v", state.Runs)
			}
		})
	}
}

// The account's last import is replaced by the next, and read back.
func TestImportAccount_KeepsTheAccountsLastImport(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			repo := New(&mockDB{db: d.db})
			at := time.Date(2026, 12, 2, 9, 0, 0, 123000000, time.UTC)
			for i, key := range []string{"first", "second"} {
				exported := at.Add(time.Duration(i) * time.Hour)
				err := repo.ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(s AccountImportState) (AccountImportRows, error) {
					if (s.Last == nil) != (i == 0) || (i == 1 && (s.Last.Key != "first" || !s.Last.ExportedAt.Equal(at))) {
						t.Errorf("import %d saw last %+v", i, s.Last)
					}
					return AccountImportRows{Last: &model.AccountImport{UserID: aiUser, ExportedAt: exported, Key: key, Result: `{"tasks":1}`, UpdatedAt: exported}}, nil
				})
				if err != nil {
					t.Fatalf("ImportAccount %d: %v", i, err)
				}
			}
			state, err := repo.AccountImportState(context.Background(), aiUser, AccountImportIDs{})
			var n int64
			d.db.Model(&model.AccountImport{}).Count(&n)
			if err != nil || n != 1 || state.Last == nil || state.Last.Key != "second" || !state.Last.ExportedAt.Equal(at.Add(time.Hour)) || state.Last.Result != `{"tasks":1}` {
				t.Errorf("%d rows, last %+v (%v): want the second only", n, state.Last, err)
			}
		})
	}
}

func TestImportAccount_AFailedLastImportWritesNothing(t *testing.T) {
	db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	seedAccountImport(t, db)
	boom := errors.New("boom")
	err := db.Callback().Create().Before("gorm:create").Register("fail_account_imports", func(db *gorm.DB) {
		if db.Statement.Table == "account_imports" {
			_ = db.AddError(boom)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	err = New(&mockDB{db: db}).ImportAccount(context.Background(), aiUser, AccountImportIDs{}, func(AccountImportState) (AccountImportRows, error) {
		rows := importRows(at)
		rows.Last = &model.AccountImport{UserID: aiUser, ExportedAt: at}
		return rows, nil
	})
	var n int64
	db.Model(&model.Workspace{}).Where("id = ?", 1000).Count(&n)
	if !errors.Is(err, boom) || n != 0 {
		t.Errorf("ImportAccount returned %v and wrote %d workspaces, want the error and none", err, n)
	}
}

// The read of when subtasks ran fails on its own.
func TestAccountImportState_StopsAtAFailedReadOfRuns(t *testing.T) {
	db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	seedAccountImport(t, db)
	if err := db.Create(&model.Task{ID: 7000, UserID: aiUser, WorkspaceID: 13, Title: "t", Status: "completed"}).Error; err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := db.Callback().Query().After("gorm:query").Register("fail_runs", func(db *gorm.DB) {
		if strings.Contains(db.Statement.SQL.String(), "parent_id IN") {
			_ = db.AddError(boom)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(&mockDB{db: db}).AccountImportState(context.Background(), aiUser, AccountImportIDs{Tasks: []int64{7000}}); !errors.Is(err, boom) {
		t.Errorf("AccountImportState returned %v, want the read's error", err)
	}
}
