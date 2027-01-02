// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"
	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// exportDatabases are a SQLite file, and a database of its own on the Postgres
// AGENTRQ_TEST_POSTGRES_DSN names, when it is set.
func exportDatabases(t *testing.T) map[string]*gorm.DB {
	t.Helper()
	open := func(d gorm.Dialector) *gorm.DB {
		db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if conns, err := db.DB(); err == nil {
				_ = conns.Close()
			}
		})
		return db
	}
	dbs := map[string]*gorm.DB{"sqlite": open(sqlite.Open("file:" + filepath.Join(t.TempDir(), "agentrq.db")))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := open(postgres.Open(dsn))
		name := fmt.Sprintf("crud_export_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = open(postgres.Open(dsn + " dbname=" + name))
	}
	return dbs
}

// What an account owns is in its export and nothing of another's of the same
// person, but for their settings, which are the person's on every account.
func TestExportAccountData_IsOfOneAccountWithThePersonsSettings(t *testing.T) {
	noExportCap(t)
	const person, other = int64(5), int64(9)
	for name, db := range exportDatabases(t) {
		t.Run(name, func(t *testing.T) {
			if err := db.AutoMigrate(&model.AccountMove{}, &model.AccountExport{}, &model.AccountSetting{}, &model.Preset{}, &model.Workspace{}, &model.MergedWorkspace{}, &model.WorkspaceGitSync{}, &model.Memory{}, &model.PanoDoc{}, &model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{}, &model.Skill{}, &model.SkillFile{}, &model.WorkspaceSkill{}, &model.Task{}, &model.Message{}, &model.TaskBlocker{}, &model.PanoDocTask{}); err != nil {
				t.Fatal(err)
			}
			row := displayRow(`{"timeFormat":"24h"}`)
			row.UserID = person
			rows := []any{&row}
			for i, account := range []int64{person, other} {
				id := int64(i + 1)
				rows = append(rows,
					&model.Workspace{ID: id, UserID: account, Name: fmt.Sprintf("workspace of %d", account)},
					&model.Task{ID: id, WorkspaceID: id, UserID: account, Title: fmt.Sprintf("task of %d", account)},
					&model.Preset{ID: id, UserID: account, WorkspaceID: id, Name: fmt.Sprintf("preset of %d", account)},
					&model.MergedWorkspace{OtherID: 10 + id, WorkspaceID: id, UserID: account, OtherDescription: "was another", Taken: `{"tasks":["a"]}`},
				)
			}
			for _, r := range rows {
				if err := db.Create(r).Error; err != nil {
					t.Fatalf("create %T: %v", r, err)
				}
			}
			if err := (addontest.Accounts{}).Migrate(db); err != nil {
				t.Fatal(err)
			}
			for _, id := range []int64{person, other} {
				if err := (addontest.Accounts{}).Create(db, addon.Account{ID: id, Email: fmt.Sprintf("%d@example.com", id)}); err != nil {
					t.Fatal(err)
				}
			}
			c := New(Params{Repository: base.NewWithAccounts(gormConn{db: db}, func() addon.Accounts { return accounts.WithRoot(addontest.Accounts{}) }), IDGen: &seqIDGen{n: 77}})
			for account, organization := range map[int64]string{person: "", other: "Engine Works"} {
				rs, err := exportWhole(c, entity.ExportAccountDataRequest{
					UserID: monoflake.ID(account).String(), PersonID: monoflake.ID(person).String(),
					Email: "ada@example.com", Name: "Ada", OrganizationName: organization,
				})
				if err != nil {
					t.Fatalf("of %d: %v", account, err)
				}
				if rs.OrganizationName != organization || rs.Profile.ID != person {
					t.Errorf("of %d: of %q, profile %+v", account, rs.OrganizationName, rs.Profile)
				}
				if rs.Settings[entity.SettingsDisplay][entity.SettingTimeFormat] != "24h" {
					t.Errorf("of %d: settings %v", account, rs.Settings)
				}
				if len(rs.Workspaces) != 1 || rs.Workspaces[0].Name != fmt.Sprintf("workspace of %d", account) ||
					len(rs.Tasks) != 1 || rs.Tasks[0].Title != fmt.Sprintf("task of %d", account) ||
					len(rs.Presets) != 1 || rs.Presets[0].Name != fmt.Sprintf("preset of %d", account) {
					t.Errorf("of %d: %+v, %+v, %+v", account, rs.Workspaces, rs.Tasks, rs.Presets)
				}
				if m := rs.MergedWorkspaces; len(m) != 1 || m[0].ID != 10+m[0].WorkspaceID || m[0].WorkspaceID != rs.Workspaces[0].ID || m[0].OtherDescription != "was another" || m[0].Taken != `{"tasks":["a"]}` {
					t.Errorf("of %d: what was merged is %+v", account, m)
				}
			}
		})
	}
}
