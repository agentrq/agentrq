// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// An import writes every row in one transaction, or none. These run on
// SQLite, and on Postgres too when AGENTRQ_TEST_POSTGRES_DSN names a
// throwaway database: their tables are dropped and recreated.

var accountImportTables = []any{&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.AccountLeaver{}, &model.AccountDeletion{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.Memory{}, &model.Preset{}, &model.PanoDoc{}, &model.AccountSetting{}, &model.TaskStateTransition{}, &model.AccountImport{}, &model.AccountImportJob{}, &model.ToolCall{}, &model.TaskPlan{}, &model.PanoDocTask{}, &model.TaskBlocker{}, &model.SlackTaskThread{}, &model.TaskAgentSession{}}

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
	return sqlite.Open("file:" + filepath.Join(t.TempDir(), "import.db") + "?_pragma=synchronous(0)")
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
	if err := db.Migrator().DropTable(addontest.AccountsTable); err != nil {
		t.Fatalf("drop accounts: %v", err)
	}
	if err := errors.Join(addontest.Accounts{}.Migrate(db), db.AutoMigrate(accountImportTables...)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// importRun is an import into aiUser's account of the rows plan makes.
func importRun(plan func(model.AccountImportState) (model.AccountImportRows, error)) AccountImportRun {
	return AccountImportRun{UserID: aiUser, PersonID: aiUser, Plan: plan, Finish: func(Tx) error { return nil }}
}

// readImportState is what an import of ids into aiUser's account is planned on.
func readImportState(r Repository, ids AccountImportIDs) (state model.AccountImportState, err error) {
	run := importRun(func(s model.AccountImportState) (model.AccountImportRows, error) {
		state = s
		return model.AccountImportRows{}, nil
	})
	run.IDs, run.Check = ids, true
	err = r.ImportAccount(context.Background(), run)
	return state, err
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
		&[]model.Event{{ID: 31, UserID: aiUser, Name: "deployed", PayloadGuidelines: "g"}, {ID: 32, UserID: aiOther, Name: "deployed"}},
		&[]model.EventTrigger{{ID: 33, UserID: aiUser, EventID: 31, WorkspaceID: 13, Title: "T"}, {ID: 34, UserID: aiOther, EventID: 32, WorkspaceID: 20, Title: "T"}},
		&[]model.Workflow{{ID: 35, UserID: aiUser, Name: "release", StartEventID: 31}, {ID: 36, UserID: aiOther, Name: "release"}},
		&[]model.Skill{{ID: 39, UserID: aiUser, Name: "ship"}, {ID: 40, UserID: aiOther, Name: "theirs"}},
		&[]model.WorkflowStep{{ID: 37, UserID: aiUser, WorkflowID: 35, EventID: 31, WorkspaceID: 13, Title: "S"}, {ID: 38, UserID: aiOther, WorkflowID: 36, EventID: 32, WorkspaceID: 20, Title: "S"}},
		&[]model.AccountSetting{
			{UserID: aiUser, Name: "display", Value: `{"timeFormat":"24h"}`},
			{UserID: aiOther, Name: "display", Value: `{"timeFormat":"12h"}`},
		},
	}
	for id, email := range map[int64]string{aiUser: "a@example.com", aiOther: "b@example.com"} {
		if err := (addontest.Accounts{}).Create(db, addon.Account{ID: id, Email: email}); err != nil {
			t.Fatalf("seed: %v", err)
		}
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
			state, err := readImportState(keptByAddOn(t, d.db), AccountImportIDs{})
			if err != nil {
				t.Fatalf("model.AccountImportState: %v", err)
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

// An import is planned on, and an export has, the account's own events and
// what follows from them.
func TestAccountEventsAreItsOwn(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			state, err := accountImportState(d.db, aiUser, aiUser, AccountImportIDs{})
			if err != nil || len(state.Events) != 1 || state.Events[0].ID != 31 || state.Events[0].PayloadGuidelines != "g" ||
				len(state.Workflows) != 1 || state.Workflows[0].StartEventID != 31 || !slices.Equal(state.Triggers, []int64{33}) || !reflect.DeepEqual(state.Skills, []model.Skill{{ID: 39, Name: "ship"}}) {
				t.Errorf("planned on %+v, %+v, %v, %v", state.Events, state.Workflows, state.Triggers, err)
			}
			repo := keptByAddOn(t, d.db)
			triggers, err := repo.ExportEventTriggers(context.Background(), aiUser)
			if err != nil || len(triggers) != 1 || triggers[0].ID != 33 {
				t.Errorf("triggers %+v, %v", triggers, err)
			}
			steps, err := repo.ExportWorkflowSteps(context.Background(), aiUser)
			if err != nil || len(steps) != 1 || steps[0].ID != 37 {
				t.Errorf("steps %+v, %v", steps, err)
			}
		})
	}
}

func TestAccountImportState_AnAccountWithNoSupervisor(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			if err := (addontest.Accounts{}).Create(d.db, addon.Account{ID: aiUser, Email: "a@example.com"}); err != nil {
				t.Fatal(err)
			}
			state, err := readImportState(keptByAddOn(t, d.db), AccountImportIDs{})
			if err != nil {
				t.Fatalf("model.AccountImportState: %v", err)
			}
			if state.Supervisor.ID != 0 || state.Presets == nil || state.Memories == nil || state.Settings == nil {
				t.Errorf("state %+v, want no supervisor and empty lists", state)
			}
		})
	}
}

// importRows are rows of every kind, more of each than one batch holds.
func importRows(at time.Time) model.AccountImportRows {
	var tasks []model.Task
	var messages []model.Message
	var transitions []model.TaskStateTransition
	for i := range accountImportBatch + 1 {
		id := int64(2000 + i)
		tasks = append(tasks, model.Task{ID: id, UserID: aiUser, WorkspaceID: 1000, Title: strings.Repeat("t", 255), Status: "completed", CreatedBy: "human", Assignee: "agent", CreatedAt: at, UpdatedAt: at})
		messages = append(messages, model.Message{ID: 5000 + int64(i), TaskID: id, UserID: aiUser, Sender: "agent", Text: "done", CreatedAt: at})
		transitions = append(transitions, model.TaskStateTransition{UserID: aiUser, WorkspaceID: 1000, TaskID: id, ToState: model.TaskStateCompleted, CreatedAt: at})
	}
	return model.AccountImportRows{
		Workspaces:      []model.Workspace{{ID: 1000, UserID: aiUser, Name: strings.Repeat("w", 128), CreatedAt: at, UpdatedAt: at, ClearContextDefault: true}},
		Tasks:           slices.Values(tasks),
		Messages:        slices.Values(messages),
		Transitions:     slices.Values(transitions),
		Memories:        slices.Values([]model.Memory{{ID: 3000, UserID: aiUser, WorkspaceID: 1000, Name: strings.Repeat("m", 29) + ".md", Content: "m", Version: 1}}),
		Presets:         slices.Values([]model.Preset{{ID: 4000, UserID: aiUser, WorkspaceID: 0, Name: strings.Repeat("p", 64), Body: "b"}}),
		PanoDocs:        slices.Values([]model.PanoDoc{{ID: 6000, UserID: aiUser, Title: strings.Repeat("d", 200), Markdown: "# d", Excerpt: "# d", Version: 1, ExpiresAt: at.AddDate(1, 0, 0)}}),
		Settings:        []model.AccountSetting{{UserID: aiUser, Name: "display", Value: `{"timeFormat":"12h"}`, UpdatedAt: at}},
		Skills:          []model.Skill{{ID: 7400, UserID: aiUser, Name: strings.Repeat("s", 64), Description: strings.Repeat("d", 1024)}},
		SkillFiles:      slices.Values([]model.SkillFile{{ID: 7500, SkillID: 7400, Path: strings.Repeat("p", 255), StorageID: "b", Version: 1}}),
		WorkspaceSkills: slices.Values([]model.WorkspaceSkill{{ID: 7600, UserID: aiUser, SkillID: 7400, WorkspaceID: 1000}}),
		Events:          []model.Event{{ID: 7000, UserID: aiUser, Name: strings.Repeat("e", 129)}},
		Workflows:       []model.Workflow{{ID: 7100, UserID: aiUser, Name: strings.Repeat("w", 129), StartEventID: 7000, Layout: []byte(`{}`)}},
		Triggers:        slices.Values([]model.EventTrigger{{ID: 7200, UserID: aiUser, EventID: 7000, WorkspaceID: 1000, Title: strings.Repeat("t", 255), Assignee: "agent"}}),
		WorkflowSteps:   slices.Values([]model.WorkflowStep{{ID: 7300, UserID: aiUser, WorkflowID: 7100, EventID: 7000, WorkspaceID: 1000, Title: strings.Repeat("s", 255), Assignee: "agent"}}),
		TargetTriggers: func() []model.EventTrigger {
			return []model.EventTrigger{{ID: 7201, UserID: aiUser, EventID: 7000, TargetKind: "project", TargetID: 5, Title: "T"}}
		},
	}
}

// lastImport has run keep last.
func lastImport(run AccountImportRun, last model.AccountImport) AccountImportRun {
	plan := run.Plan
	run.Plan = func(s model.AccountImportState) (model.AccountImportRows, error) {
		rows, err := plan(s)
		rows.Last = func() model.AccountImport { return last }
		return rows, err
	}
	return run
}

func TestImportAccount_WritesEveryRowInOneGo(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
			var seen model.AccountImportState
			err := keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(s model.AccountImportState) (model.AccountImportRows, error) {
				seen = s
				return importRows(at), nil
			}))
			if err != nil {
				t.Fatalf("ImportAccount: %v", err)
			}
			if seen.Supervisor.ID != 11 || len(seen.Presets) != 3 {
				t.Errorf("plan saw %+v, want the account's state", seen)
			}
			counts := map[string]int64{}
			for name, m := range map[string]any{"workspaces": &model.Workspace{}, "tasks": &model.Task{}, "messages": &model.Message{}, "memories": &model.Memory{}, "presets": &model.Preset{}, "docs": &model.PanoDoc{},
				"events": &model.Event{}, "workflows": &model.Workflow{}, "triggers": &model.EventTrigger{}, "steps": &model.WorkflowStep{}, "skills": &model.Skill{}, "on": &model.WorkspaceSkill{}} {
				var n int64
				d.db.Model(m).Where("user_id = ? AND id >= 1000", aiUser).Count(&n)
				counts[name] = n
			}
			var history int64
			d.db.Model(&model.TaskStateTransition{}).Where("user_id = ? AND to_state = ?", aiUser, model.TaskStateCompleted).Count(&history)
			if history != accountImportBatch+1 {
				t.Errorf("%d history rows, want one a task", history)
			}
			want := map[string]int64{"workspaces": 1, "tasks": accountImportBatch + 1, "messages": accountImportBatch + 1, "memories": 1, "presets": 1, "docs": 1, "events": 1, "workflows": 1, "triggers": 2, "steps": 1, "skills": 1, "on": 1}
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
			err := keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return model.AccountImportRows{}, refused
			}))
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
			err := keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				rows := importRows(at)
				// The account already has preset 1.
				rows.Presets = slices.Values([]model.Preset{{ID: 1, UserID: aiUser, Name: "again", Body: "b"}})
				return rows, nil
			}))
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
			err = keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return importRows(at), nil
			}))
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
			err := keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				t.Error("planned an import for no account")
				return model.AccountImportRows{}, nil
			}))
			if !errors.Is(err, ErrNoAccount) || !errors.Is(err, ErrNotFound) {
				t.Errorf("ImportAccount returned %v, want ErrNoAccount", err)
			}
		})
	}
}

// Each read the state is made of fails on its own when its table is gone.
func TestAccountImportState_StopsAtAFailedRead(t *testing.T) {
	for _, gone := range []any{addontest.AccountsTable, &model.AccountImport{}, &model.Workspace{}, &model.Preset{}, &model.Memory{}, &model.AccountSetting{}, &model.Task{}, &model.PanoDoc{}} {
		t.Run(fmt.Sprintf("%T", gone), func(t *testing.T) {
			db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			seedAccountImport(t, db)
			repo := keptByAddOn(t, db)
			if err := db.Migrator().DropTable(gone); err != nil {
				t.Fatal(err)
			}
			if _, err := readImportState(repo, AccountImportIDs{Tasks: []int64{1}, PanoDocs: []int64{1}}); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("model.AccountImportState returned %v, want the read's error", err)
			}
		})
	}
}

func TestImportAccount_StopsAtAFailedRead(t *testing.T) {
	for _, gone := range []any{addontest.AccountsTable, &model.Workspace{}} {
		t.Run(fmt.Sprintf("%T", gone), func(t *testing.T) {
			db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			seedAccountImport(t, db)
			repo := keptByAddOn(t, db)
			if err := db.Migrator().DropTable(gone); err != nil {
				t.Fatal(err)
			}
			err := repo.ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return model.AccountImportRows{}, nil
			}))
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
			err := keptByAddOn(t, d.db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return model.AccountImportRows{}, nil
			}))
			if err != nil {
				t.Fatalf("ImportAccount: %v", err)
			}
		})
	}
}

func TestAccountImportState_NoAccountIsNotFound(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			if _, err := readImportState(keptByAddOn(t, d.db), AccountImportIDs{}); !errors.Is(err, ErrNotFound) {
				t.Errorf("model.AccountImportState returned %v, want ErrNotFound", err)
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
			docs := []model.PanoDoc{{ID: 8000, UserID: aiUser, Title: "mine"}, {ID: 8001, UserID: aiOther, Title: "theirs"}, {ID: 8002, UserID: 77, Title: "of one deleted"}}
			mustCreate(t, d.db, &model.AccountDeletion{UserID: 77, DeletedAt: at})
			ids.Tasks = append(ids.Tasks, 9999)
			ids.PanoDocs = []int64{8000, 8001, 8002, 9999}
			for _, r := range []any{&tasks, &docs} {
				if err := d.db.CreateInBatches(r, 50).Error; err != nil {
					t.Fatal(err)
				}
			}
			state, err := readImportState(keptByAddOn(t, d.db), ids)
			if err != nil {
				t.Fatalf("model.AccountImportState: %v", err)
			}
			if len(state.Tasks) != accountImportBatch+2 || state.Tasks[7000] != (model.AccountImportHeld{Mine: true, WorkspaceID: 13, Status: "completed"}) ||
				state.Tasks[7000+accountImportBatch+1] != (model.AccountImportHeld{}) {
				t.Errorf("tasks %d held, %+v and %+v", len(state.Tasks), state.Tasks[7000], state.Tasks[7000+accountImportBatch+1])
			}
			if _, held := state.Tasks[9999]; held {
				t.Error("an id nobody holds is held")
			}
			if state.PanoDocs[8002] != (model.AccountImportHeld{Leaving: true}) || state.PanoDocs[8001].Leaving {
				t.Errorf("an account being deleted: %+v", state.PanoDocs)
			}
			if len(state.PanoDocs) != 3 || !state.PanoDocs[8000].Mine || state.PanoDocs[8001].Mine || state.PanoDocs[8000].WorkspaceID != 0 {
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
			repo := keptByAddOn(t, d.db)
			at := time.Date(2026, 12, 2, 9, 0, 0, 123000000, time.UTC)
			for i := range 2 {
				exported := at.Add(time.Duration(i) * time.Hour)
				run := importRun(func(s model.AccountImportState) (model.AccountImportRows, error) {
					if (s.Last == nil) != (i == 0) || (i == 1 && (s.Last.JobID != 1 || !s.Last.ExportedAt.Equal(at))) {
						t.Errorf("import %d saw last %+v", i, s.Last)
					}
					return model.AccountImportRows{}, nil
				})
				run = lastImport(run, model.AccountImport{UserID: aiUser, ExportedAt: exported, JobID: int64(i + 1), Sections: "{}", Result: `{"tasks":1}`, ImportedAt: exported})
				if err := repo.ImportAccount(context.Background(), run); err != nil {
					t.Fatalf("ImportAccount %d: %v", i, err)
				}
			}
			state, err := readImportState(repo, AccountImportIDs{})
			var n int64
			d.db.Model(&model.AccountImport{}).Count(&n)
			if err != nil || n != 1 || state.Last == nil || state.Last.JobID != 2 || !state.Last.ImportedAt.Equal(at.Add(time.Hour)) || !state.Last.ExportedAt.Equal(at.Add(time.Hour)) || state.Last.Result != `{"tasks":1}` {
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
	run := importRun(func(model.AccountImportState) (model.AccountImportRows, error) { return importRows(at), nil })
	err = keptByAddOn(t, db).ImportAccount(context.Background(), lastImport(run, model.AccountImport{UserID: aiUser, ExportedAt: at}))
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
	mustCreate(t, db, &model.PanoDoc{ID: 8001, UserID: aiOther, Title: "theirs"})
	boom := errors.New("boom")
	err := db.Callback().Query().After("gorm:query").Register("fail_runs", func(db *gorm.DB) {
		if sql := db.Statement.SQL.String(); strings.Contains(sql, "parent_id IN") || strings.Contains(sql, "account_deletions") || strings.Contains(sql, "cron_schedule`,") {
			_ = db.AddError(boom)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, ids := range []AccountImportIDs{{Tasks: []int64{7000}}, {Starting: []int64{7000}}, {PanoDocs: []int64{8001}}} {
		if _, err := readImportState(keptByAddOn(t, db), ids); !errors.Is(err, boom) {
			t.Errorf("model.AccountImportState returned %v, want the read's error", err)
		}
	}
}

// A check runs the add-ons' hooks for the workspaces and docs the import
// would make, and Finish, and leaves nothing written.
func TestImportAccount_ACheckRunsTheHooksAndWritesNothing(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			rec := &hookRec{}
			SetHooks([]addon.Hooks{rec.hooks()})
			t.Cleanup(func() { SetHooks(nil) })
			repo, at := keptByAddOn(t, d.db), time.Now().UTC()
			run := lastImport(importRun(func(model.AccountImportState) (model.AccountImportRows, error) { return importRows(at), nil }), model.AccountImport{UserID: aiUser})
			finished := 0
			run.Check, run.Finish = true, func(tx Tx) error {
				finished++
				if n := countRows(tx, &model.Workspace{}, "id = ?", 1000); n != 1 {
					t.Errorf("Finish saw %d of the workspace", n)
				}
				return nil
			}
			if err := repo.ImportAccount(context.Background(), run); err != nil || finished != 1 {
				t.Fatalf("the check: %v, finished %d times", err, finished)
			}
			if got, want := rec.took(), "ObjectCreated workspace 1000 501; ObjectCreated event 7000 501; ObjectCreated workflow 7100 501; ObjectCreated skill 7400 501; ObjectCreated pano 6000 501"; got != want {
				t.Errorf("the check ran %q, want %q", got, want)
			}
			if n := countRows(d.db, &model.Workspace{}, "id = ?", 1000) + countRows(d.db, &model.PanoDoc{}, "id = ?", 6000) + countRows(d.db, &model.AccountImport{}, "1 = 1"); n != 0 {
				t.Errorf("the check left %d rows", n)
			}
			run.Check = false
			for _, refused := range []error{errHook, errors.New("no section")} {
				rec.fail = "ObjectCreated"
				if !errors.Is(refused, errHook) {
					rec.fail = ""
					run.Finish = func(Tx) error { return refused }
				}
				if err := repo.ImportAccount(context.Background(), run); !errors.Is(err, refused) {
					t.Errorf("ImportAccount returned %v, want %v", err, refused)
				}
				if n := countRows(d.db, &model.Workspace{}, "id = ?", 1000); n != 0 {
					t.Errorf("%v left the workspace", refused)
				}
			}
			run = importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return model.AccountImportRows{PanoDocs: importRows(at).PanoDocs}, nil
			})
			rec.fail = "ObjectCreated"
			if err := repo.ImportAccount(context.Background(), run); !errors.Is(err, errHook) {
				t.Errorf("a refused doc: %v", err)
			}
		})
	}
}

// The settings read are the person's, not the account's; and a workspace
// that keeps a new task's context comes in keeping it.
func TestImportAccount_ThePersonsSettingsAndAFalseDefault(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			run := importRun(func(s model.AccountImportState) (model.AccountImportRows, error) {
				if len(s.Settings) != 1 || s.Settings[0].UserID != aiOther {
					t.Errorf("settings %+v, want the person's", s.Settings)
				}
				return model.AccountImportRows{Workspaces: []model.Workspace{{ID: 1000, UserID: aiUser, Name: "keeps"}, {ID: 1001, UserID: aiUser, Name: "clears", ClearContextDefault: true}}}, nil
			})
			run.PersonID = aiOther
			if err := keptByAddOn(t, d.db).ImportAccount(context.Background(), run); err != nil {
				t.Fatal(err)
			}
			if countRows(d.db, &model.Workspace{}, "id = 1000 AND clear_context_default = ?", false) != 1 || countRows(d.db, &model.Workspace{}, "id = 1001 AND clear_context_default = ?", true) != 1 {
				t.Error("clear_context_default is not as the rows had it")
			}
		})
	}
}

// What came in with old dates is no older than its import to the cleanup of
// finished tasks, and people still see the old dates.
func TestFinishedTasks_AnImportCountsAsATouch(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			ctx, repo := context.Background(), keptByAddOn(t, d.db)
			run := importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				return model.AccountImportRows{Tasks: slices.Values([]model.Task{{ID: 2000, UserID: aiUser, WorkspaceID: 13, Title: "old", Status: "completed", CreatedAt: ftOld, UpdatedAt: ftOld}})}, nil
			})
			if err := repo.ImportAccount(ctx, lastImport(run, model.AccountImport{UserID: aiUser, ExportedAt: ftNow, ImportedAt: ftNow})); err != nil {
				t.Fatal(err)
			}
			if err := d.db.Create(&model.Task{ID: 2001, UserID: aiOther, WorkspaceID: 20, Title: "old", Status: "completed", CreatedAt: ftOld, UpdatedAt: ftOld}).Error; err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				user   int64
				before time.Time
				want   int64
			}{{aiUser, ftBefore, 0}, {aiUser, ftNow, 0}, {aiUser, ftNow.Add(time.Second), 1}, {aiOther, ftBefore, 1}} {
				if n, err := repo.CountFinishedTasks(ctx, c.user, c.before, nil); err != nil || n != c.want {
					t.Errorf("account %d has %d untouched since %v (%v), want %d", c.user, n, c.before, err, c.want)
				}
			}
			if _, err := repo.DeleteFinishedTask(ctx, 13, 2000, aiUser, ftBefore, model.DocsStamp{}); !errors.Is(err, ErrNotFound) {
				t.Errorf("deleting the imported task: %v, want ErrNotFound", err)
			}
			var task model.Task
			if err := d.db.Take(&task, 2000).Error; err != nil || !task.UpdatedAt.Equal(ftOld) {
				t.Errorf("task %+v, %v: want it with its old date", task, err)
			}
		})
	}
}

// A fork comes in with its parent's settings as they are now, whatever the
// file says of it; one whose parent is gone, or another account's, does not.
func TestImportAccount_AForkTakesItsParentsSettings(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			if err := d.db.Model(&model.Workspace{}).Where("id = ?", 13).Updates(map[string]any{"allow_all_commands": true, "self_learning_loop_note": "learn", "clear_context_default": false}).Error; err != nil {
				t.Fatal(err)
			}
			repo := keptByAddOn(t, d.db)
			fork := func(id, of int64) AccountImportRun {
				return importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
					return model.AccountImportRows{Workspaces: []model.Workspace{{ID: id, UserID: aiUser, ForkOfID: of, Name: "fork", SelfLearningLoopNote: "mine", ClearContextDefault: true}}}, nil
				})
			}
			if err := repo.ImportAccount(context.Background(), fork(1000, 13)); err != nil {
				t.Fatal(err)
			}
			var w model.Workspace
			if err := d.db.Take(&w, 1000).Error; err != nil || !w.AllowAllCommands || w.ClearContextDefault || w.SelfLearningLoopNote != "learn" {
				t.Errorf("fork %+v, %v: want its parent's settings", w, err)
			}
			if err := repo.ImportAccount(context.Background(), fork(1001, 20)); !errors.Is(err, ErrNotFound) {
				t.Errorf("a fork of another account's workspace: %v", err)
			}
		})
	}
}

// The write that keeps a false default fails the import like any other.
func TestImportAccount_AFailedDefaultWritesNothing(t *testing.T) {
	db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	seedAccountImport(t, db)
	repo, boom := keptByAddOn(t, db), errors.New("boom")
	if err := db.Callback().Update().Before("gorm:update").Register("fail_default", func(tx *gorm.DB) {
		if tx.Statement.Table == "workspaces" {
			_ = tx.AddError(boom)
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := repo.ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
		return model.AccountImportRows{Workspaces: []model.Workspace{{ID: 1000, UserID: aiUser, Name: "keeps"}}}, nil
	}))
	if n := countRows(db, &model.Workspace{}, "id = ?", 1000); !errors.Is(err, boom) || n != 0 {
		t.Errorf("ImportAccount returned %v and left %d", err, n)
	}
}

// On Postgres, whose transactions run at once, a workspace the account has
// waits to be deleted until the import that may write into it is over, and
// takes other changes meanwhile.
func TestImportAccount_HoldsTheAccountsWorkspaces(t *testing.T) {
	if os.Getenv("AGENTRQ_TEST_POSTGRES_DSN") == "" {
		t.Skip("needs Postgres")
	}
	db := accountImportDBs(t)[1].db
	seedAccountImport(t, db)
	var ws model.Workspace
	if err := db.Where("user_id = ?", aiUser).Take(&ws).Error; err != nil {
		t.Fatal(err)
	}
	impatient := func(change func(tx *gorm.DB) error) error {
		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SET LOCAL lock_timeout = '100ms'").Error; err != nil {
				return err
			}
			return change(tx)
		})
	}
	remove := func(tx *gorm.DB) error { _, err := lockWorkspace(tx, ws.ID, aiUser); return err }
	err := keptByAddOn(t, db).ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
		if err := impatient(func(tx *gorm.DB) error {
			return tx.Model(&model.Workspace{}).Where("id = ?", ws.ID).Update("description", "changed").Error
		}); err != nil {
			t.Errorf("a change of its settings waited: %v", err)
		}
		if err := impatient(remove); err == nil {
			t.Error("it could be deleted while the import writes into it")
		}
		return model.AccountImportRows{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := impatient(remove); err != nil {
		t.Errorf("after the import: %v", err)
	}
}

// Whatever statement of an import fails, the import fails with it and leaves
// nothing behind.
func TestImportAccount_AnyFailedStatementWritesNothing(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			repo, boom := keptByAddOn(t, d.db), errors.New("boom")
			fails, n := 0, 0
			step := func(tx *gorm.DB) {
				if n++; n == fails {
					_ = tx.AddError(boom)
				}
			}
			cb := d.db.Callback()
			if err := errors.Join(cb.Query().Before("gorm:query").Register("sweep", step), cb.Create().Before("gorm:create").Register("sweep", step),
				cb.Update().Before("gorm:update").Register("sweep", step), cb.Raw().Before("gorm:raw").Register("sweep", step), cb.Row().Before("gorm:row").Register("sweep", step)); err != nil {
				t.Fatal(err)
			}
			at := time.Now().UTC()
			if err := d.db.Create(&model.Task{ID: 900, UserID: aiUser, WorkspaceID: 13, Title: "here", Status: "notstarted"}).Error; err != nil {
				t.Fatal(err)
			}
			var site model.Workspace
			var here model.Task
			d.db.Take(&site, 13)
			d.db.Take(&here, 900)
			run := lastImport(importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
				rows := importRows(at)
				rows.Workspaces = append(rows.Workspaces, model.Workspace{ID: 1001, UserID: aiUser, ForkOfID: 1000, Name: "fork"}, model.Workspace{ID: 1002, UserID: aiUser, Name: "keeps"})
				rows.TaskStarts = []model.Task{{ID: 900, UserID: aiUser, Status: "notstarted", UpdatedAt: here.UpdatedAt, EventID: 31}}
				rows.WorkspaceSettings = []model.AccountImportSettings{{Workspace: model.Workspace{ID: 13, UserID: aiUser, UpdatedAt: site.UpdatedAt, InputSendDelaySeconds: 30}, Columns: []string{"InputSendDelaySeconds"}}}
				return rows, nil
			}), model.AccountImport{UserID: aiUser, ExportedAt: at, ImportedAt: at})
			run.PersonID = aiOther // whom it asks first whether they left
			left := func() (left int64) {
				fails = 0
				for _, m := range []any{&model.Workspace{}, &model.Task{}, &model.Message{}, &model.Memory{}, &model.Preset{}, &model.PanoDoc{}, &model.Event{}, &model.Workflow{}, &model.EventTrigger{}, &model.WorkflowStep{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}} {
					left += countRows(d.db, m, "id >= ?", 1000)
				}
				left += countRows(d.db, &model.Task{}, "id = 900 AND event_id = ?", 31) + countRows(d.db, &model.Workspace{}, "id = 13 AND input_send_delay_seconds = ?", 30)
				return left + countRows(d.db, &model.AccountImport{}, "user_id = ?", aiUser)
			}
			for i := 1; ; i++ {
				fails, n = i, 0
				err := repo.ImportAccount(context.Background(), run)
				if n < i {
					if err != nil || i < 15 {
						t.Fatalf("an import of %d statements: %v", n, err)
					}
					break
				}
				if !errors.Is(err, boom) {
					t.Errorf("statement %d failed, and the import returned %v", i, err)
				}
				if n := left(); n != 0 {
					t.Fatalf("statement %d failed, and %d rows are left", i, n)
				}
			}
			if left() == 0 {
				t.Error("the import that failed nowhere wrote nothing")
			}
		})
	}
}

// A task whose account's last import cannot be read is not deleted.
func TestFinishedTasks_AnImportThatCannotBeReadKeepsTheTask(t *testing.T) {
	db := openAccountImportDB(t, sqliteFile(t), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	seedAccountImport(t, db)
	if err := errors.Join(db.Create(&model.Task{ID: 2000, UserID: aiUser, WorkspaceID: 13, Title: "old", Status: "completed", CreatedAt: ftOld, UpdatedAt: ftOld}).Error,
		db.Migrator().DropTable(&model.AccountImport{})); err != nil {
		t.Fatal(err)
	}
	_, err := keptByAddOn(t, db).DeleteFinishedTask(context.Background(), 13, 2000, aiUser, ftBefore, model.DocsStamp{})
	if n := countRows(db, &model.Task{}, "id = ?", 2000); err == nil || errors.Is(err, ErrNotFound) || n != 1 {
		t.Errorf("deleting it returned %v and left %d", err, n)
	}
}

// Only an import whose commit failed may be written, and on SQLite, which loses
// no reply, not even that.
func TestImportAccount_TellsAFailedCommitApart(t *testing.T) {
	ctx, at := context.Background(), time.Now().UTC()
	run := importRun(func(model.AccountImportState) (model.AccountImportRows, error) { return importRows(at), nil })
	for name, run := range map[string]AccountImportRun{"no last import": run, "one": lastImport(run, model.AccountImport{UserID: aiUser, ExportedAt: at, ImportedAt: at})} {
		for _, d := range accountImportDBs(t) {
			t.Run(name+" on "+d.name, func(t *testing.T) {
				seedAccountImport(t, d.db)
				keptByAddOn(t, d.db)
				db := d.db.Session(&gorm.Session{NewDB: true, Context: ctx})
				db.Statement.ConnPool = lostCommit{db.Statement.ConnPool}
				lost := NewWithAccounts(connOf{db}, func() addon.Accounts { return keptAccounts })
				if err := lost.ImportAccount(ctx, run); err == nil || errors.Is(err, ErrCommit) != (d.name == "postgres") {
					t.Errorf("a lost reply = %v", err)
				}
				if n := countRows(d.db, &model.Skill{}, "id = ?", 7400); n != 1 {
					t.Errorf("%d skills are stored", n)
				}
				if err := lost.ImportAccount(ctx, run); err == nil || errors.Is(err, ErrCommit) {
					t.Errorf("a clash = %v", err)
				}
			})
		}
	}
}

func TestImportAccount_CompletesWhatIsHere(t *testing.T) {
	for _, d := range accountImportDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			seedAccountImport(t, d.db)
			at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
			for _, r := range []any{
				&[]model.Task{
					{ID: 7000, UserID: aiUser, WorkspaceID: 13, Title: "Weekly", Body: "b", Status: "cron", CronSchedule: "0 9 * * 1", UpdatedAt: at},
					{ID: 7001, UserID: aiUser, WorkspaceID: 13, Title: "Linked", Status: "notstarted", EventID: 31, UpdatedAt: at},
					{ID: 7002, UserID: aiOther, WorkspaceID: 20, Title: "Theirs", Status: "notstarted", UpdatedAt: at},
				},
				&model.Workspace{ID: 14, UserID: aiUser, Name: "fork", ForkOfID: 13, InputSendDelaySeconds: 5, UpdatedAt: at},
			} {
				if err := d.db.Create(r).Error; err != nil {
					t.Fatal(err)
				}
			}
			repo := keptByAddOn(t, d.db)
			state, err := readImportState(repo, AccountImportIDs{Starting: []int64{7000, 7001, 7002, 7003}})
			if err != nil || len(state.Starting) != 2 {
				t.Fatalf("read %+v, %v", state.Starting, err)
			}
			for _, s := range state.Starting {
				if s.Body != "" || s.Title == "" || s.WorkspaceID != 13 || !s.UpdatedAt.Equal(at) || (s.ID == 7001) != (s.EventID == 31) {
					t.Errorf("read %+v", s)
				}
			}
			var site model.Workspace
			d.db.Take(&site, 13)
			start := func(id int64) model.Task {
				return model.Task{ID: id, UserID: aiUser, Status: "cron", UpdatedAt: at, ChangedForUserID: aiOther, CompletionTriggerType: 2, EventID: 31, WorkflowID: 35, WorkflowDepth: 1, TriggerID: 33}
			}
			with := func(change func(*model.Task)) model.Task {
				task := start(7000)
				change(&task)
				return task
			}
			set := func(id int64, seen time.Time) model.AccountImportSettings {
				return model.AccountImportSettings{Workspace: model.Workspace{ID: id, UserID: aiUser, UpdatedAt: seen, InputSendDelaySeconds: 30, Name: "never"}, Columns: []string{"InputSendDelaySeconds"}}
			}
			bring := func(tasks []model.Task, workspaces ...model.AccountImportSettings) error {
				return repo.ImportAccount(context.Background(), importRun(func(model.AccountImportState) (model.AccountImportRows, error) {
					return model.AccountImportRows{TaskStarts: tasks, WorkspaceSettings: workspaces}, nil
				}))
			}
			for name, tc := range map[string]struct {
				err  error
				want error
			}{
				"a task linked since":         {bring([]model.Task{start(7000), start(7001)}), ErrVersionConflict},
				"a task finished since":       {bring([]model.Task{with(func(t *model.Task) { t.Status = "notstarted" })}), ErrVersionConflict},
				"a task edited since":         {bring([]model.Task{with(func(t *model.Task) { t.UpdatedAt = at.Add(-time.Second) })}), ErrVersionConflict},
				"another account's task":      {bring([]model.Task{start(7002)}), ErrVersionConflict},
				"a workspace changed since":   {bring([]model.Task{start(7000)}, set(13, site.UpdatedAt.Add(-time.Second))), ErrVersionConflict},
				"another account's workspace": {bring(nil, set(20, at)), ErrNotFound},
			} {
				if !errors.Is(tc.err, tc.want) {
					t.Errorf("%s: %v, want %v", name, tc.err, tc.want)
				}
			}
			if n := countRows(d.db, &model.Task{}, "workflow_id = ?", 35); n != 0 {
				t.Fatalf("%d tasks were linked by an import that failed", n)
			}
			if err := bring([]model.Task{start(7000)}, set(13, site.UpdatedAt)); err != nil {
				t.Fatal(err)
			}
			var task model.Task
			d.db.Take(&task, 7000)
			if task.EventID != 31 || task.WorkflowID != 35 || task.CompletionTriggerType != 2 || task.WorkflowDepth != 1 || task.TriggerID != 33 || task.ChangedForUserID != aiOther || !task.UpdatedAt.Equal(at) || task.Body != "b" || task.Status != "cron" {
				t.Errorf("the task is %+v", task)
			}
			for _, id := range []int64{13, 14} {
				var w model.Workspace
				if d.db.Take(&w, id); w.InputSendDelaySeconds != 30 || w.Name == "never" || !w.UpdatedAt.After(at) {
					t.Errorf("the workspace is %+v", w)
				}
			}
		})
	}
}
