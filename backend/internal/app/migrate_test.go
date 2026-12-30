// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Every model migrates, and the task latency tables are among them: without
// them, closing a task fails, since its latency is written in the same
// transaction.
func TestMigratedModels(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(migratedModels()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, table := range []string{"task_latencies", "hourly_task_latencies", "daily_task_latencies", "monthly_task_latencies", "task_state_transitions", "pano_docs", "pano_files", "pano_comments", "hooks", "hook_registrations", "hook_deliveries", "hook_delivery_keys"} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("%s is not migrated", table)
		}
	}
}

// The hooks' queue is claimed, and each registration's log read newest first,
// through composite indexes; a tag missing on one column builds an index on the
// other alone, which still exists by name.
func TestHookIndexesCoverTheirColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(migratedModels()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for name, cols := range map[string]string{
		"idx_hook_deliveries_registration_id_id":     "(`registration_id`,`id`)",
		"idx_hook_deliveries_status_next_attempt_at": "(`status`,`next_attempt_at`)",
		"idx_hook_deliveries_received_at":            "(`received_at`)",
		"idx_hook_delivery_keys_created_at":          "(`created_at`)",
		"idx_hook_registrations_user_id":             "(`user_id`)",
		"idx_hook_registrations_hook_id":             "(`hook_id`)",
		"uk_hooks_user_id_name":                      "(`user_id`,`name`)",
	} {
		var ddl string
		if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?", name).Scan(&ddl).Error; err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(ddl, cols) {
			t.Errorf("%s = %q, want it on %s", name, ddl, cols)
		}
	}
}

// A database migrated before the token was hashed has a NOT NULL token
// column no insert fills; migrating drops it, and keeps the rest.
func TestMigrateDropsThePlainHookToken(t *testing.T) {
	// A file: every pooled connection to ":memory:" is a database of its own.
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The table as the release before the hash made it.
	type legacy struct {
		model.HookRegistration
		Token string `gorm:"type:char(8);not null"`
	}
	if err := db.Table("hook_registrations").AutoMigrate(&legacy{}); err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	m := db.Migrator()
	if m.HasColumn(&model.HookRegistration{}, "token") || !m.HasColumn(&model.HookRegistration{}, "token_hash") {
		t.Error("the plain token column is still there, or the hash is missing")
	}
	if err := db.Create(&model.HookRegistration{ID: 1, Name: "n", TokenHash: "h"}).Error; err != nil {
		t.Errorf("insert after migrating: %v", err)
	}
	// A second run finds nothing to drop.
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
}

// A database that ran an earlier main has the upload in the job's row. No
// insert fills it any more, so it goes, whether it was NOT NULL or not, and
// jobs of before stay.
func TestMigrateDropsTheUploadInTheRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testMigrateDropsTheUploadInTheRow(t, db)
}

func TestMigrateDropsTheUploadInTheRow_Postgres(t *testing.T) {
	db, err := gorm.Open(postgres.Open(freshPostgres(t)), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := db.DB(); err == nil {
			_ = c.Close()
		}
	})
	testMigrateDropsTheUploadInTheRow(t, db)
}

func testMigrateDropsTheUploadInTheRow(t *testing.T, db *gorm.DB) {
	t.Helper()
	type legacy struct {
		ID        int64 `gorm:"primaryKey;autoIncrement:false"`
		UserID    int64 `gorm:"not null"`
		CreatedAt time.Time
		Status    int16  `gorm:"not null"`
		File      []byte `gorm:"not null"`
	}
	jobs := func() *gorm.DB { return db.Table("account_import_jobs") }
	if err := jobs().AutoMigrate(&legacy{}); err != nil {
		t.Fatal(err)
	}
	if err := jobs().Create(&legacy{ID: 1, UserID: 7, Status: model.AccountImportDone, File: []byte("gz")}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	if db.Migrator().HasColumn(&model.AccountImportJob{}, "file") {
		t.Error("the upload's column is still there")
	}
	if err := db.Create(&model.AccountImportJob{ID: 2, UserID: 7, Status: model.AccountImportQueued, FileKey: "k"}).Error; err != nil {
		t.Errorf("a new job: %v", err)
	}
	var n int64
	if err := db.Model(&model.AccountImportJob{}).Where("kind = 'account'").Count(&n).Error; err != nil || n != 2 {
		t.Errorf("%d jobs, %v", n, err)
	}
}

// misspeltHistory is the config's history as #2121 made it, with one row.
func misspeltHistory(t *testing.T, db *gorm.DB) {
	t.Helper()
	type history struct {
		Version        int64     `gorm:"primaryKey;autoIncrement"`
		Val            []byte    `gorm:"not null"`
		OverridenAt    time.Time `gorm:"not null"`
		OverridenBy    int64     `gorm:"not null"`
		OverrideReason string    `gorm:"type:varchar(255);not null"`
	}
	table := db.Table("_app_configuration_histories")
	if err := table.AutoMigrate(&history{}); err != nil {
		t.Fatal(err)
	}
	row := history{Val: []byte("{}"), OverridenAt: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC), OverridenBy: 7, OverrideReason: "why"}
	if err := db.Table("_app_configuration_histories").Create(&row).Error; err != nil {
		t.Fatal(err)
	}
}

// A history with the misspelt columns keeps its rows under the right names,
// and takes new ones.
func TestMigrateRenamesTheHistoryColumns(t *testing.T) {
	check := func(t *testing.T, db *gorm.DB) {
		misspeltHistory(t, db)
		// The second run finds nothing to rename.
		for range 2 {
			if err := migrateSchema(db); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Create(&model.AppConfigurationHistory{Val: []byte("{}"), OverriddenAt: time.Now(), OverriddenBy: 8, OverrideReason: "again"}).Error; err != nil {
			t.Fatalf("insert after migrating: %v", err)
		}
		var rows []model.AppConfigurationHistory
		if err := db.Order("version").Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].Version != 1 || rows[0].OverriddenBy != 7 || rows[0].OverrideReason != "why" ||
			!rows[0].OverriddenAt.Equal(time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)) || rows[1].Version != 2 {
			t.Errorf("rows = %+v", rows)
		}
		for _, old := range []string{"overriden_at", "overriden_by"} {
			if db.Migrator().HasColumn(&model.AppConfigurationHistory{}, old) {
				t.Errorf("%s is still there", old)
			}
		}
	}
	t.Run("sqlite", func(t *testing.T) { check(t, oldServerDB(t)) })
	t.Run("postgres", func(t *testing.T) { check(t, openPostgres(t, freshPostgres(t))) })
}

// A column that cannot be renamed stops the migration.
func TestMigrateFailsWhenAHistoryColumnCannotBeRenamed(t *testing.T) {
	failing := errors.New("injected")
	db := oldServerDB(t)
	misspeltHistory(t, db)
	_ = db.Callback().Raw().Before("gorm:raw").Register("fail", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "RENAME COLUMN") {
			_ = tx.AddError(failing)
		}
	})
	if err := migrateSchema(db); !errors.Is(err, failing) {
		t.Errorf("err = %v", err)
	}
}

// The webhooks tables v0.22.10 made are dropped, with their rows.
func TestMigrateDropsTheWebhooksTables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE webhooks (id integer PRIMARY KEY, url text)",
		"CREATE TABLE webhook_deliveries (id integer PRIMARY KEY, webhook_id integer, payload blob)",
		"INSERT INTO webhooks VALUES (1, 'https://x.io')",
		"INSERT INTO webhook_deliveries VALUES (1, 1, '{}')",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"webhooks", "webhook_deliveries"} {
		if db.Migrator().HasTable(table) {
			t.Errorf("%s is still there", table)
		}
	}
	// A database that never had them migrates as before.
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
}

// A webhooks table that cannot be dropped stops the migration.
func TestMigrateFailsWhenTheWebhooksTablesCannotBeDropped(t *testing.T) {
	failing := errors.New("injected")
	for _, table := range []string{"webhook_deliveries", "webhooks"} {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		_ = db.Callback().Raw().Before("gorm:raw").Register("fail", func(tx *gorm.DB) {
			if tx.Statement.SQL.String() == "DROP TABLE IF EXISTS "+table {
				_ = tx.AddError(failing)
			}
		})
		if err := migrateSchema(db); !errors.Is(err, failing) {
			t.Errorf("%s: err = %v", table, err)
		}
	}
}

// The team tables of servers from before Teams was an add-on, with the
// columns the tests below read: the server moves them by name, whether Teams
// is linked or not, so they are written out here as those servers had them. Their
// names are exported for gorm, which skips an embedded type that is not.
type (
	OldTeamsRow struct {
		ID   int64  `gorm:"primaryKey;autoIncrement:false"`
		Name string `gorm:"type:varchar(128);not null"`
	}
	OldMemberRow struct {
		ID     int64 `gorm:"primaryKey;autoIncrement:false"`
		TeamID int64 `gorm:"not null;uniqueIndex:uk_team_members_team_id_user_id,priority:1"`
		UserID int64 `gorm:"not null;uniqueIndex:uk_team_members_team_id_user_id,priority:2"`
	}
	OldShareRow struct {
		ID          int64 `gorm:"primaryKey;autoIncrement:false"`
		TeamID      int64 `gorm:"not null"`
		WorkspaceID int64 `gorm:"not null"`
	}
)

// oldServerDB is a database with no table yet, for a server with no add-on
// linked: the team tables are moved without Teams.
func oldServerDB(t *testing.T) *gorm.DB {
	t.Helper()
	withAddOns(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// A database migrated while teams had roles, share labels and a memory file
// has NOT NULL role columns no insert fills; migrating drops them, the label
// and the memory table, and keeps the rows.
func TestMigrateDropsTeamRolesLabelsAndMemory(t *testing.T) {
	db := oldServerDB(t)
	type member struct {
		OldMemberRow
		Role string `gorm:"type:varchar(16);not null"`
	}
	type invitation struct {
		InvitationBeforeExpiry
		Role string `gorm:"type:varchar(16);not null"`
	}
	type share struct {
		OldShareRow
		GroupName string `gorm:"type:varchar(128);not null"`
	}
	type memory struct {
		ID      int64 `gorm:"primaryKey"`
		Content string
	}
	for table, m := range map[string]any{"team_members": &member{}, "team_invitations": &invitation{}, "workspace_shares": &share{}, "team_memories": &memory{}} {
		if err := db.Table(table).AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Table("team_members").Create(&member{OldMemberRow: OldMemberRow{ID: 1, TeamID: 2, UserID: 3}, Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	m := db.Migrator()
	if m.HasColumn("addon_teams_members", "role") || m.HasColumn("addon_teams_invitations", "role") || m.HasColumn("addon_teams_workspace_shares", "group_name") {
		t.Error("a role or group column is still there")
	}
	if m.HasTable("team_memories") {
		t.Error("team_memories is still there")
	}
	var n int64
	if err := db.Table("addon_teams_members").Where("id = 1").Count(&n).Error; err != nil || n != 1 {
		t.Errorf("the member row is gone: %d, %v", n, err)
	}
	if err := db.Table("addon_teams_members").Create(&OldMemberRow{ID: 4, TeamID: 2, UserID: 5}).Error; err != nil {
		t.Errorf("insert a member after migrating: %v", err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
}

// A column that cannot be dropped fails the migration rather than leaving a
// NOT NULL role behind to refuse every new member.
func TestMigrateFailsWhenARoleCannotBeDropped(t *testing.T) {
	db := oldServerDB(t)
	// The members table under its old name, before the rename.
	if err := db.Table("team_members").AutoMigrate(&OldMemberRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE team_members ADD COLUMN role varchar(16) NOT NULL DEFAULT 'owner'").Error; err != nil {
		t.Fatal(err)
	}
	full := errors.New("disk full")
	if err := db.Callback().Raw().Before("gorm:raw").Register("fail_drop_role", func(tx *gorm.DB) {
		if sql := strings.ToLower(tx.Statement.SQL.String()); strings.Contains(sql, "team_members") && strings.Contains(sql, "drop") {
			_ = tx.AddError(full)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); !errors.Is(err, full) {
		t.Errorf("migrate = %v, want the failed drop", err)
	}
}

// Invitations already expired when the expiry sweep arrives are marked
// counted, so its first run reports none of them; open ones are left to it,
// and a later run marks nothing.
// InvitationBeforeExpiry is an invitation as stored before the expiry sweep.
type InvitationBeforeExpiry struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	TeamID    int64
	Email     string
	InvitedBy int64
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

func TestMigrateMarksInvitationsAlreadyExpired(t *testing.T) {
	db := oldServerDB(t)
	type before = InvitationBeforeExpiry
	if err := db.Table("team_invitations").AutoMigrate(&before{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, inv := range []before{{ID: 1, Email: "old@x", TokenHash: "a", ExpiresAt: now.Add(-time.Hour)}, {ID: 2, Email: "open@x", TokenHash: "b", ExpiresAt: now.Add(time.Hour)}} {
		if err := db.Table("team_invitations").Create(&inv).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	var marked []int64
	db.Table("addon_teams_invitations").Where("expiry_counted_at IS NOT NULL").Pluck("id", &marked)
	if len(marked) != 1 || marked[0] != 1 {
		t.Errorf("marked %v, want only the invitation already expired", marked)
	}
	// Once the column exists, the open one expiring is the sweep's to count.
	db.Table("addon_teams_invitations").Where("id = 2").Update("expires_at", now.Add(-time.Minute))
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Table("addon_teams_invitations").Where("expiry_counted_at IS NULL").Count(&n)
	if n != 1 {
		t.Errorf("a second migration left %d unmarked, want 1", n)
	}
}

func TestMigrateFailsWhenExpiredInvitationsCannotBeMarked(t *testing.T) {
	db := oldServerDB(t)
	if err := db.Table("team_invitations").AutoMigrate(&InvitationBeforeExpiry{}); err != nil {
		t.Fatal(err)
	}
	full := errors.New("disk full")
	if err := db.Callback().Update().Before("gorm:update").Register("fail_mark", func(tx *gorm.DB) {
		if tx.Statement.Table == "team_invitations" {
			_ = tx.AddError(full)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); !errors.Is(err, full) {
		t.Errorf("migrate = %v, want the failed mark", err)
	}
}

// The team tables take the Teams add-on's names, keeping their rows; a second
// start finds nothing to do.
func TestMigrateRenamesTeamTables(t *testing.T) {
	db := oldServerDB(t)
	if err := db.Table("teams").AutoMigrate(&OldTeamsRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_members").AutoMigrate(&OldMemberRow{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("teams").Create(&OldTeamsRow{ID: 7, Name: "core"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_members").Create(&OldMemberRow{ID: 1, TeamID: 7, UserID: 3}).Error; err != nil {
		t.Fatal(err)
	}
	// Every other team table a released server had, and the name Teams reads
	// it under now.
	renames := map[string]string{
		"teams":                      "addon_teams_teams",
		"team_members":               "addon_teams_members",
		"team_invitations":           "addon_teams_invitations",
		"workspace_shares":           "addon_teams_workspace_shares",
		"team_skill_choices":         "addon_teams_skill_choices",
		"team_workspaces":            "addon_teams_workspaces",
		"pano_doc_shares":            "addon_teams_pano_doc_shares",
		"memory_exclusions":          "addon_teams_memory_exclusions",
		"team_management_activities": "addon_teams_management_activities",
		"team_workspace_git_syncs":   "addon_teams_workspace_git_syncs",
	}
	for from := range renames {
		if err := db.Exec("CREATE TABLE IF NOT EXISTS " + from + " (id integer PRIMARY KEY, expires_at datetime)").Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrateSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	m := db.Migrator()
	for from, to := range renames {
		if m.HasTable(from) {
			t.Errorf("%s is still there", from)
		}
		if !m.HasTable(to) {
			t.Errorf("%s is missing", to)
		}
	}
	var team OldTeamsRow
	if err := db.Table("addon_teams_teams").First(&team, 7).Error; err != nil || team.Name != "core" {
		t.Errorf("the team = %+v, %v", team, err)
	}
	var n int64
	if err := db.Table("addon_teams_members").Where("team_id = 7").Count(&n).Error; err != nil || n != 1 {
		t.Errorf("members = %d, %v", n, err)
	}
	// Its indexes came with it, under their own names.
	if !m.HasIndex("addon_teams_members", "uk_team_members_team_id_user_id") {
		t.Error("the members table lost its unique index")
	}
}

// Both names, as after a rollback and a second upgrade: the empty one goes
// and the one with rows stays, under the new name; rows under both refuse the
// start, dropping nothing.
func TestMigrateTeamTablesUnderBothNames(t *testing.T) {
	open := func(oldRow, newRow bool) *gorm.DB {
		db := oldServerDB(t)
		for _, table := range []string{"teams", "addon_teams_teams"} {
			if err := db.Table(table).AutoMigrate(&OldTeamsRow{}); err != nil {
				t.Fatal(err)
			}
		}
		if oldRow {
			db.Table("teams").Create(&OldTeamsRow{ID: 1, Name: "old"})
		}
		if newRow {
			db.Table("addon_teams_teams").Create(&OldTeamsRow{ID: 2, Name: "new"})
		}
		return db
	}
	names := func(db *gorm.DB) []string {
		var got []string
		db.Table("addon_teams_teams").Order("id").Pluck("name", &got)
		return got
	}
	for _, c := range []struct {
		name           string
		oldRow, newRow bool
		want           []string
	}{
		{"rows under the new name", false, true, []string{"new"}},
		{"rows under the old name", true, false, []string{"old"}},
		{"no rows", false, false, nil},
	} {
		db := open(c.oldRow, c.newRow)
		if err := migrateSchema(db); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if db.Migrator().HasTable("teams") {
			t.Errorf("%s: the old table is still there", c.name)
		}
		if got := names(db); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: teams = %v, want %v", c.name, got, c.want)
		}
	}
	db := open(true, true)
	var both errTeamTablesBoth
	if err := migrateSchema(db); !errors.As(err, &both) || !strings.Contains(err.Error(), "teams and addon_teams_teams") {
		t.Errorf("migrate = %v, want a refusal naming both tables", err)
	}
	if !db.Migrator().HasTable("teams") || len(names(db)) != 1 {
		t.Error("a refused start dropped something")
	}
}

// eachMigrateDB runs fn on an empty SQLite file, and on an empty Postgres
// database when AGENTRQ_TEST_POSTGRES_DSN names a server.
func eachMigrateDB(t *testing.T, fn func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=synchronous(OFF)"), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		fn(t, db)
	})
	t.Run("postgres", func(t *testing.T) { fn(t, openPostgres(t, freshPostgres(t))) })
}

// SQLite's guard on messages comes off for the migration, so one that rebuilds
// the tasks table goes through, and goes back on. A start that cannot do
// either says so.
func TestAStartRebuildsTheTasksTableUnderTheGuard(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "a.db")+"?_pragma=synchronous(OFF)"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	// A column of another type than the model's, which AutoMigrate alters by
	// rebuilding the table.
	for _, change := range []string{"ALTER TABLE tasks DROP COLUMN title", "ALTER TABLE tasks ADD COLUMN title integer"} {
		if err := db.Exec(change).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateSchema(db); err != nil {
		t.Fatalf("a start that rebuilds tasks: %v", err)
	}
	if err := db.Create(&model.Message{ID: 1, TaskID: 99}).Error; err == nil {
		t.Error("a message of no task was written: the guard is off")
	}

	broken := errors.New("refused")
	var fails string
	if err := db.Callback().Raw().Before("gorm:raw").Register("test:refuse", func(tx *gorm.DB) {
		if fails != "" && strings.HasPrefix(tx.Statement.SQL.String(), fails) {
			_ = tx.AddError(broken)
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{"DROP TRIGGER", "CREATE TRIGGER"} {
		fails = statement
		if err := migrateSchema(db); !errors.Is(err, broken) {
			t.Errorf("%s refused: %v", statement, err)
		}
	}
}

// A start with nothing to change makes no index again: on a large table that
// keeps everybody waiting who writes to it. What it drops is not there.
func TestASecondStartRebuildsNoIndex(t *testing.T) {
	eachMigrateDB(t, func(t *testing.T, db *gorm.DB) {
		if err := withMigrationLock(db, migrateSchema); err != nil {
			t.Fatal(err)
		}
		var ran []string
		note := func(tx *gorm.DB) { ran = append(ran, tx.Statement.SQL.String()) }
		if err := db.Callback().Raw().Before("gorm:raw").Register("test:ran", note); err != nil {
			t.Fatal(err)
		}
		if err := withMigrationLock(db, migrateSchema); err != nil {
			t.Fatal(err)
		}
		if len(ran) == 0 {
			t.Fatal("no statement was seen")
		}
		var indexes []string
		query := "SELECT name FROM sqlite_master WHERE type = 'index'"
		if db.Dialector.Name() == "postgres" {
			query = "SELECT indexname FROM pg_indexes WHERE schemaname = CURRENT_SCHEMA()"
		}
		if err := db.Raw(query).Scan(&indexes).Error; err != nil || len(indexes) == 0 {
			t.Fatalf("indexes: %d, %v", len(indexes), err)
		}
		for _, s := range ran {
			// SQLite's guard on messages is put back at every start, which
			// reads no row.
			if strings.HasPrefix(s, "CREATE TRIGGER IF NOT EXISTS messages_need_their_task") {
				continue
			}
			if strings.HasPrefix(s, "CREATE") || strings.HasPrefix(s, "REINDEX") {
				t.Errorf("a start with nothing to change ran %s", s)
			}
			if name, drops := strings.CutPrefix(s, "DROP INDEX IF EXISTS "); drops && slices.Contains(indexes, strings.Trim(name, "`\"")) {
				t.Errorf("a start with nothing to change dropped %s", name)
			}
		}
	})
}

// Two events of one name, which a server could be left with that lost the
// index, do not stop it from starting.
func TestAStartWithTwoEventsOfOneName(t *testing.T) {
	eachMigrateDB(t, func(t *testing.T, db *gorm.DB) {
		if err := withMigrationLock(db, migrateSchema); err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("DROP INDEX idx_events_name_user_id").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&[]model.Event{{ID: 1, UserID: 5, Name: "deploy"}, {ID: 2, UserID: 5, Name: "deploy"}}).Error; err != nil {
			t.Fatal(err)
		}
		if err := withMigrationLock(db, migrateSchema); err != nil {
			t.Fatalf("the start: %v", err)
		}
		var names []string
		if err := db.Model(&model.Event{}).Order("id").Pluck("name", &names).Error; err != nil || !slices.Equal(names, []string{"deploy", "deploy_2"}) {
			t.Errorf("names = %q, %v", names, err)
		}
	})
}

// A name index that cannot be made stops the start, which says which.
func TestMigrateFailsWhenANameIndexCannotBeMade(t *testing.T) {
	db := oldServerDB(t)
	// Without the account's column there is nothing to index.
	if err := db.Exec("CREATE TABLE events (id integer PRIMARY KEY, name text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err == nil || !strings.Contains(err.Error(), "idx_events_name_user_id") {
		t.Errorf("migrate = %v, want it to name the index", err)
	}
}

// A start that cannot make the index of the pending messages says so: without
// it every list and count of what waits reads every thread.
func TestAStartThatCannotIndexThePendingMessagesSaysSo(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.Exec("CREATE TABLE idx_messages_pending (id INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateDatabase(db); err == nil || !strings.HasPrefix(err.Error(), "index the pending messages: ") {
		t.Fatalf("migrate = %v, want the index's error", err)
	}
}

// pendingIndexIsValid is whether Postgres answers queries from the index of the
// pending messages; false too while it is there but half built.
func pendingIndexIsValid(t *testing.T, db *gorm.DB) (there, valid bool) {
	t.Helper()
	var found []bool
	if err := db.Raw("SELECT indisvalid FROM pg_index WHERE indexrelid = to_regclass('idx_messages_pending')").Scan(&found).Error; err != nil {
		t.Fatal(err)
	}
	return len(found) == 1, len(found) == 1 && found[0]
}

// writingBesideTheBuild starts the index's build while a message is being
// written, and returns once the build waits for that write.
func writingBesideTheBuild(t *testing.T, ctx context.Context, db, other *gorm.DB) (writer *gorm.DB, built chan error) {
	t.Helper()
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Task{ID: 1, Status: "ongoing"}).Error; err != nil {
		t.Fatal(err)
	}
	writer = other.Begin()
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&model.Message{ID: 1, TaskID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	built = make(chan error, 1)
	go func() { built <- base.MakePendingIndex(db.WithContext(ctx)) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var waiting int64
		if err := other.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND query LIKE 'CREATE INDEX%' AND wait_event_type = 'Lock'").Scan(&waiting).Error; err != nil {
			t.Fatal(err)
		}
		if waiting == 1 {
			return writer, built
		}
		if time.Now().After(deadline) {
			t.Fatal("the build never waited for the write")
		}
	}
}

// An older server beside the one that starts goes on writing messages while
// the index is built, and a third one starting does not wait for it.
func TestMessagesAreWrittenWhileThePendingIndexIsBuilt(t *testing.T) {
	dsn := freshPostgres(t)
	db, other := openPostgres(t, dsn), openPostgres(t, dsn)
	writer, built := writingBesideTheBuild(t, context.Background(), db, other)
	if err := other.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '2s'").Error; err != nil {
			return err
		}
		return tx.Create(&model.Message{ID: 2, TaskID: 1}).Error
	}); err != nil {
		t.Fatalf("a message written during the build: %v", err)
	}
	if err := base.MakePendingIndex(other); err != nil {
		t.Fatalf("a second start during the build: %v", err)
	}
	if err := writer.Commit().Error; err != nil {
		t.Fatal(err)
	}
	if err := <-built; err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, valid := pendingIndexIsValid(t, db); !valid {
		t.Fatal("the index is not valid")
	}
}

// A build cut off leaves an invalid index, which the next start makes again;
// a start that cannot says so.
func TestAnInterruptedPendingIndexIsMadeAgain(t *testing.T) {
	dsn := freshPostgres(t)
	db, other := openPostgres(t, dsn), openPostgres(t, dsn)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	writer, built := writingBesideTheBuild(t, ctx, db, other)
	stop()
	if err := <-built; err == nil {
		t.Fatal("a build cut off reported no error")
	}
	// Its session ends a little later, and holds the build and its lock till then.
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var building int64
		if err := other.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND query LIKE 'CREATE INDEX%'").Scan(&building).Error; err != nil {
			t.Fatal(err)
		}
		if building == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the build cut off never ended")
		}
	}
	if err := writer.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	if there, valid := pendingIndexIsValid(t, db); !there || valid {
		t.Fatalf("after a build cut off: there %v, valid %v; want an invalid index", there, valid)
	}

	broken := errors.New("refused")
	var fails string
	refuse := func(tx *gorm.DB) {
		if fails != "" && strings.HasPrefix(tx.Statement.SQL.String(), fails) {
			_ = tx.AddError(broken)
		}
	}
	for _, err := range []error{
		db.Callback().Raw().Before("gorm:raw").Register("test:refuse", refuse),
		db.Callback().Row().Before("gorm:row").Register("test:refuse", refuse),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{"SELECT pg_try_advisory_lock", "SELECT indisvalid", "DROP INDEX"} {
		fails = statement
		if err := base.MakePendingIndex(db); !errors.Is(err, broken) {
			t.Errorf("%s refused: %v", statement, err)
		}
	}
	fails = ""
	for start := range 2 {
		if err := base.MakePendingIndex(db); err != nil {
			t.Fatalf("start %d after it: %v", start+1, err)
		}
		if _, valid := pendingIndexIsValid(t, db); !valid {
			t.Fatalf("start %d after it: the index is not valid", start+1)
		}
	}
}

// Other servers start while one builds the index. The build holds no migration
// lock, so they migrate meanwhile; and one of an older release still waiting in
// pg_advisory_lock for it, which the build waits for, is not waiting for the
// builder: inside the lock the two would deadlock.
func TestAServerStartingDuringTheIndexBuildDoesNotDeadlockIt(t *testing.T) {
	dsn := freshPostgres(t)
	db, other := openPostgres(t, dsn), openPostgres(t, dsn)
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Task{ID: 1, Status: "ongoing"}).Error; err != nil {
		t.Fatal(err)
	}
	writer := openPostgres(t, dsn).Begin()
	t.Cleanup(func() { writer.Rollback() })
	if err := writer.Create(&model.Message{ID: 1, TaskID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	waitFor := func(what, query string) {
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var n int64
			if err := other.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE ?", query).Scan(&n).Error; err != nil {
				t.Fatal(err)
			}
			if n == 1 {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never waited", what)
			}
		}
	}
	started := make(chan error, 1)
	go func() { started <- migrateDatabase(db) }()
	waitFor("the build", "CREATE INDEX%")

	// A server starting now is not held up.
	if err := withMigrationLock(openPostgres(t, dsn), migrateSchema); err != nil {
		t.Fatalf("a server starting during the build: %v", err)
	}

	// And one waits for the lock while somebody else holds it.
	held, release, holding := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		holding <- withMigrationLock(openPostgres(t, dsn), func(*gorm.DB) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	waited := make(chan error, 1)
	go func() {
		waited <- withMigrationLock(openPostgres(t, dsn), func(*gorm.DB) error { return nil })
	}()
	waitFor("the second server", "SELECT pg_advisory_lock%")
	if err := writer.Commit().Error; err != nil {
		t.Fatal(err)
	}
	close(release)
	for name, done := range map[string]chan error{"the holder": holding, "the waiting server": waited, "the build": started} {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s never finished", name)
		}
	}
	if _, valid := pendingIndexIsValid(t, db); !valid {
		t.Fatal("the index is not valid")
	}
}
