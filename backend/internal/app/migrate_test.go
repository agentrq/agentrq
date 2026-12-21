// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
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
	for _, table := range []string{"task_latencies", "hourly_task_latencies", "daily_task_latencies", "monthly_task_latencies", "task_state_transitions", "pano_docs", "pano_files", "pano_comments", "hooks", "hook_registrations", "hook_deliveries", "hook_delivery_keys", "addon_teams_teams", "addon_teams_members", "addon_teams_invitations", "addon_teams_workspace_shares", "addon_teams_management_activities"} {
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

// A database migrated while teams had roles, share labels and a memory file
// has NOT NULL role columns no insert fills; migrating drops them, the label
// and the memory table, and keeps the rows.
func TestMigrateDropsTeamRolesLabelsAndMemory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	type member struct {
		teammodel.TeamMember
		Role string `gorm:"type:varchar(16);not null"`
	}
	type invitation struct {
		teammodel.TeamInvitation
		Role string `gorm:"type:varchar(16);not null"`
	}
	type share struct {
		teammodel.WorkspaceShare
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
	if err := db.Table("team_members").Create(&member{TeamMember: teammodel.TeamMember{ID: 1, TeamID: 2, UserID: 3}, Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	m := db.Migrator()
	if m.HasColumn(&teammodel.TeamMember{}, "role") || m.HasColumn(&teammodel.TeamInvitation{}, "role") || m.HasColumn(&teammodel.WorkspaceShare{}, "group_name") {
		t.Error("a role or group column is still there")
	}
	if m.HasTable("team_memories") {
		t.Error("team_memories is still there")
	}
	var n int64
	if err := db.Model(&teammodel.TeamMember{}).Where("id = 1").Count(&n).Error; err != nil || n != 1 {
		t.Errorf("the member row is gone: %d, %v", n, err)
	}
	if err := db.Create(&teammodel.TeamMember{ID: 4, TeamID: 2, UserID: 5}).Error; err != nil {
		t.Errorf("insert a member after migrating: %v", err)
	}
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
}

// A column that cannot be dropped fails the migration rather than leaving a
// NOT NULL role behind to refuse every new member.
func TestMigrateFailsWhenARoleCannotBeDropped(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// The members table under its old name, before the rename.
	if err := db.Table("team_members").AutoMigrate(&teammodel.TeamMember{}); err != nil {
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
// invitationBeforeExpiry is an invitation as stored before the expiry sweep.
type invitationBeforeExpiry struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	TeamID    int64
	Email     string
	InvitedBy int64
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}

func TestMigrateMarksInvitationsAlreadyExpired(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	type before = invitationBeforeExpiry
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
	db.Model(&teammodel.TeamInvitation{}).Where("expiry_counted_at IS NOT NULL").Pluck("id", &marked)
	if len(marked) != 1 || marked[0] != 1 {
		t.Errorf("marked %v, want only the invitation already expired", marked)
	}
	// Once the column exists, the open one expiring is the sweep's to count.
	db.Model(&teammodel.TeamInvitation{}).Where("id = 2").Update("expires_at", now.Add(-time.Minute))
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&teammodel.TeamInvitation{}).Where("expiry_counted_at IS NULL").Count(&n)
	if n != 1 {
		t.Errorf("a second migration left %d unmarked, want 1", n)
	}
}

func TestMigrateFailsWhenExpiredInvitationsCannotBeMarked(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_invitations").AutoMigrate(&invitationBeforeExpiry{}); err != nil {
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
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Table("teams").AutoMigrate(&teammodel.Team{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_members").AutoMigrate(&teammodel.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("teams").Create(&teammodel.Team{ID: 7, Name: "core"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_members").Create(&teammodel.TeamMember{ID: 1, TeamID: 7, UserID: 3}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrateSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	m := db.Migrator()
	for _, names := range teammodel.TeamTableRenames {
		if m.HasTable(names[0]) {
			t.Errorf("%s is still there", names[0])
		}
		if !m.HasTable(names[1]) {
			t.Errorf("%s is missing", names[1])
		}
	}
	var team teammodel.Team
	if err := db.First(&team, 7).Error; err != nil || team.Name != "core" {
		t.Errorf("the team = %+v, %v", team, err)
	}
	var n int64
	if err := db.Model(&teammodel.TeamMember{}).Where("team_id = 7").Count(&n).Error; err != nil || n != 1 {
		t.Errorf("members = %d, %v", n, err)
	}
	// Its indexes came with it, under their own names.
	if !m.HasIndex(&teammodel.TeamMember{}, "uk_team_members_team_id_user_id") {
		t.Error("the members table lost its unique index")
	}
}

// Both names, as after a rollback and a second upgrade: the empty one goes
// and the one with rows stays, under the new name; rows under both refuse the
// start, dropping nothing.
func TestMigrateTeamTablesUnderBothNames(t *testing.T) {
	open := func(oldRow, newRow bool) *gorm.DB {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "a.db")), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"teams", "addon_teams_teams"} {
			if err := db.Table(table).AutoMigrate(&teammodel.Team{}); err != nil {
				t.Fatal(err)
			}
		}
		if oldRow {
			db.Table("teams").Create(&teammodel.Team{ID: 1, Name: "old"})
		}
		if newRow {
			db.Table("addon_teams_teams").Create(&teammodel.Team{ID: 2, Name: "new"})
		}
		return db
	}
	names := func(db *gorm.DB) []string {
		var got []string
		db.Model(&teammodel.Team{}).Order("id").Pluck("name", &got)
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

// The server renames the team tables by a copy of the Teams add-on's names,
// as it does whether Teams is linked or not: the two stay the same.
func TestTeamTableRenamesAreTeams(t *testing.T) {
	if !reflect.DeepEqual(teamTableRenames, teammodel.TeamTableRenames) {
		t.Errorf("the server renames %v; Teams names %v", teamTableRenames, teammodel.TeamTableRenames)
	}
}
