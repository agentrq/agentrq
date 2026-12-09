// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// migrationLockKey is the Postgres advisory lock every instance holds while it
// migrates: "agentrq" in ASCII. Any constant would do, as long as it never
// changes, since instances of two releases must agree on it.
const migrationLockKey int64 = 0x6167656e747271

// withMigrationLock runs migrate while holding the migration lock, so instances
// starting together migrate one at a time: GORM checks for a column and then
// adds it, and two instances doing that at once leave the loser failing with
// "already exists". The one that waited then finds nothing left to do.
//
// It all runs on one pinned connection, which holds the lock: a migration on
// any other connection would deadlock a pool of one. A holder that dies takes
// its session, and the lock, with it. SQLite is a single host, so it has
// nothing to lock.
func withMigrationLock(db *gorm.DB, migrate func(conn *gorm.DB) error) error {
	if db.Dialector.Name() != "postgres" {
		return migrate(db)
	}
	return db.Connection(func(pinned *gorm.DB) error {
		// A fresh statement per call that keeps the pinned connection.
		conn := pinned.Session(&gorm.Session{NewDB: true})
		zlog.Info().Msg("migrate: taking the migration lock; this waits while another instance migrates")
		if err := conn.Exec("SELECT pg_advisory_lock(?)", migrationLockKey).Error; err != nil {
			return fmt.Errorf("take the migration lock: %w", err)
		}
		defer conn.Exec("SELECT pg_advisory_unlock(?)", migrationLockKey)
		return migrate(conn)
	})
}

// migrateSchema brings the schema up to date with the models.
func migrateSchema(conn *gorm.DB) error {
	// Drop old single-column unique index on push_subscriptions.endpoint — replaced
	// by composite uniqueIndex(endpoint, workspace_id) to allow one subscription per
	// browser per workspace.
	_ = conn.Exec("DROP INDEX IF EXISTS uni_push_subscriptions_endpoint").Error

	// idx_events_name_user_id / idx_workflows_name_user_id were created over
	// `name` alone despite their names, because only the Name field carried
	// the uniqueIndex tag. That made event and workflow names unique across
	// every account rather than per user. AutoMigrate will not redefine an
	// index that already exists, so the stale ones are dropped here and
	// recreated as the composite the model now declares. Dropping is safe:
	// the new index is strictly looser, so any data valid under the old one
	// is valid under the new one.
	_ = conn.Exec("DROP INDEX IF EXISTS idx_events_name_user_id").Error
	_ = conn.Exec("DROP INDEX IF EXISTS idx_workflows_name_user_id").Error

	// idx_tool_calls_task_id_id, over (task_id, id), pages a task's tool calls
	// and covers every query the task_id index served.
	_ = conn.Exec("DROP INDEX IF EXISTS idx_tool_calls_task_id").Error

	// A team workspace's skill is unique by name in its team workspace, so
	// the unique index on skills gained team_workspace_id; AutoMigrate
	// creates the new one but never drops the old, which would refuse two
	// team workspaces a skill of the same name.
	_ = conn.Exec("DROP INDEX IF EXISTS uk_skills_user_id_workspace_id_name").Error

	// v0.22.10 shipped webhooks, since taken off main until they are ready;
	// their tables go with them. The webhooks branch takes this out when it
	// lands, or every start would delete its webhooks.
	if err := conn.Exec("DROP TABLE IF EXISTS webhook_deliveries").Error; err != nil {
		return err
	}
	if err := conn.Exec("DROP TABLE IF EXISTS webhooks").Error; err != nil {
		return err
	}

	// Invitations already expired when the expiry sweep arrived are marked
	// counted without being counted: the first sweep would otherwise report
	// every old expiry at once, as if it had just happened.
	newExpiryColumn := !conn.Migrator().HasColumn(&model.TeamInvitation{}, "expiry_counted_at")
	if err := conn.AutoMigrate(migratedModels()...); err != nil {
		return err
	}
	if newExpiryColumn {
		now := time.Now()
		err := conn.Model(&model.TeamInvitation{}).Where("expires_at <= ? AND expiry_counted_at IS NULL", now).
			Update("expiry_counted_at", now).Error
		if err != nil {
			return err
		}
	}
	// hook_registrations.token held the plain token before it was hashed, and
	// is NOT NULL: left in place, every new registration would fail to insert.
	// No release had it, so nothing in it is worth keeping.
	//
	// Teams dropped roles and a share's "show in team as" label: the NOT NULL
	// role columns would refuse every new member and invitation. The team
	// memory file went with them.
	m := conn.Migrator()
	for _, col := range []struct {
		model  any
		column string
	}{
		{&model.HookRegistration{}, "token"},
		{&model.TeamMember{}, "role"},
		{&model.TeamInvitation{}, "role"},
		{&model.WorkspaceShare{}, "group_name"},
	} {
		if m.HasColumn(col.model, col.column) {
			if err := m.DropColumn(col.model, col.column); err != nil {
				return err
			}
		}
	}
	return m.DropTable("team_memories")
}
