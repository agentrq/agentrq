// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/base"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
)

// migrationLockKey is held while an instance migrates; an add-on that moves
// the accounts holds it too.
const migrationLockKey = accounts.MigrationLockKey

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

// migrateDatabase brings the database up to date: its schema, one instance at
// a time, and then what is built beside the servers still answering.
func migrateDatabase(db *gorm.DB) error {
	if err := withMigrationLock(db, migrateSchema); err != nil {
		return err
	}
	if err := base.MakePendingIndex(db); err != nil {
		return fmt.Errorf("index the pending messages: %w", err)
	}
	return nil
}

// migrateSchema brings the schema up to date with the models.
func migrateSchema(conn *gorm.DB) error {
	// Drop old single-column unique index on push_subscriptions.endpoint — replaced
	// by composite uniqueIndex(endpoint, workspace_id) to allow one subscription per
	// browser per workspace.
	_ = conn.Exec("DROP INDEX IF EXISTS uni_push_subscriptions_endpoint").Error

	// The guard on messages names the tasks table, so no migration can rebuild
	// that table while it stands. It goes back on after the last one.
	if err := base.AllowOrphanMessages(conn); err != nil {
		return fmt.Errorf("unguard the messages table: %w", err)
	}

	if err := base.MakeNameIndexes(conn); err != nil {
		return err
	}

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

	if err := oldTeamSteps(conn); err != nil {
		return err
	}
	if err := renameTeamTables(conn); err != nil {
		return err
	}
	if err := renameHistoryColumns(conn); err != nil {
		return err
	}
	if err := accounts.Upgrade(conn); err != nil {
		return fmt.Errorf("upgrade the users table: %w", err)
	}
	if err := conn.AutoMigrate(migratedModels()...); err != nil {
		return err
	}
	if err := handOverTeamSkills(conn); err != nil {
		return err
	}
	// hook_registrations.token held the plain token before it was hashed, and
	// is NOT NULL: left in place, every new registration would fail to insert.
	// No release had it, so nothing in it is worth keeping.
	m := conn.Migrator()
	if m.HasColumn(&model.HookRegistration{}, "token") {
		if err := m.DropColumn(&model.HookRegistration{}, "token"); err != nil {
			return err
		}
	}
	// account_import_jobs.file held the upload before it went to the store. No
	// release had it either: an import that waited then fails.
	if m.HasColumn(&model.AccountImportJob{}, "file") {
		if err := m.DropColumn(&model.AccountImportJob{}, "file"); err != nil {
			return err
		}
	}
	// Last, once every table, an add-on's too, is as its model has it.
	if err := base.MoveRootAccount(conn); err != nil {
		return fmt.Errorf("move the root account: %w", err)
	}
	if err := accounts.RecordDeletions(conn); err != nil {
		return fmt.Errorf("deleted accounts: %w", err)
	}
	if err := accounts.RecordRoot(conn); err != nil {
		return fmt.Errorf("record the root account: %w", err)
	}
	if err := base.RefuseOrphanMessages(conn); err != nil {
		return fmt.Errorf("guard the messages table: %w", err)
	}
	return nil
}

// renameHistoryColumns corrects the spelling of two columns of the config's
// history, which builds of main had before any release did. It runs before
// AutoMigrate, which would otherwise add the new ones beside them.
func renameHistoryColumns(conn *gorm.DB) error {
	m, table := conn.Migrator(), &model.AppConfigurationHistory{}
	for _, names := range [][2]string{{"overriden_at", "overridden_at"}, {"overriden_by", "overridden_by"}} {
		if !m.HasColumn(table, names[0]) {
			continue
		}
		if err := m.RenameColumn(table, names[0], names[1]); err != nil {
			return fmt.Errorf("rename %s to %s: %w", names[0], names[1], err)
		}
	}
	return nil
}

// oldTeamInvitation is the column of a team invitation oldTeamSteps adds,
// as the Teams add-on's model has it; the step runs whether Teams is linked
// or not, so it does not use Teams' model.
type oldTeamInvitation struct {
	ExpiryCountedAt *time.Time
}

// oldTeamRow names the columns oldTeamSteps drops, which no model has any
// more.
type oldTeamRow struct{}

// oldTeamSteps are the one-time team steps, run on the team tables' old
// names, before they are renamed (renameTeamTables), by table name: they stay
// for good, so a server that skips releases still hands its data over in
// shape. A server without the old tables has nothing to do.
func oldTeamSteps(conn *gorm.DB) error {
	m := conn.Migrator()
	if m.HasTable("team_invitations") {
		// Invitations already expired when the expiry sweep arrived are marked
		// counted without being counted: the first sweep would otherwise report
		// every old expiry at once, as if it had just happened. The column is
		// added here, rather than left to AutoMigrate, which runs after the
		// rename.
		invitations := conn.Table("team_invitations")
		if !invitations.Migrator().HasColumn(&oldTeamInvitation{}, "expiry_counted_at") {
			if err := invitations.Migrator().AddColumn(&oldTeamInvitation{}, "ExpiryCountedAt"); err != nil {
				return err
			}
			now := time.Now()
			err := conn.Table("team_invitations").Where("expires_at <= ? AND expiry_counted_at IS NULL", now).
				Update("expiry_counted_at", now).Error
			if err != nil {
				return err
			}
		}
	}
	// Teams dropped roles and a share's "show in team as" label: the NOT NULL
	// role columns would refuse every new member and invitation. The team
	// memory file went with them.
	for _, col := range []struct{ table, column string }{
		{"team_members", "role"},
		{"team_invitations", "role"},
		{"workspace_shares", "group_name"},
	} {
		if !m.HasTable(col.table) {
			continue
		}
		tm := conn.Table(col.table).Migrator()
		if tm.HasColumn(&oldTeamRow{}, col.column) {
			if err := tm.DropColumn(&oldTeamRow{}, col.column); err != nil {
				return err
			}
		}
	}
	return m.DropTable("team_memories")
}

// errTeamTablesBoth refuses a start that finds team rows under both a table's
// old name and its new one: neither may be dropped without losing teams.
type errTeamTablesBoth string

func (e errTeamTablesBoth) Error() string { return string(e) }

// teamTableRenames is each team table's old name and its name now, the
// Teams add-on's, in the order renameTeamTables renames them, which it does
// whether Teams is linked or not. A test of Teams' holds its tables to these
// names.
var teamTableRenames = [][2]string{
	{"teams", "addon_teams_teams"},
	{"team_members", "addon_teams_members"},
	{"team_invitations", "addon_teams_invitations"},
	{"workspace_shares", "addon_teams_workspace_shares"},
	{"team_skill_choices", "addon_teams_skill_choices"},
	{"team_workspaces", "addon_teams_workspaces"},
	{"pano_doc_shares", "addon_teams_pano_doc_shares"},
	{"memory_exclusions", "addon_teams_memory_exclusions"},
	{"team_management_activities", "addon_teams_management_activities"},
	{"team_workspace_git_syncs", "addon_teams_workspace_git_syncs"},
}

// renameTeamTables gives each team table its addon_teams_ name
// (teamTableRenames), before AutoMigrate, which would otherwise create
// empty tables under the new names and strand every team row behind them. It
// stays for good, as oldTeamSteps do. When both names exist, as after a
// rollback and a second upgrade: an empty one is dropped and the other kept,
// renamed if it is the old one; rows under both refuse the start. Indexes keep
// their names across a rename, on SQLite and Postgres alike.
func renameTeamTables(conn *gorm.DB) error {
	m := conn.Migrator()
	for _, names := range teamTableRenames {
		from, to := names[0], names[1]
		if !m.HasTable(from) {
			continue
		}
		if m.HasTable(to) {
			oldRows, err := tableRows(conn, from)
			if err != nil {
				return err
			}
			newRows, err := tableRows(conn, to)
			if err != nil {
				return err
			}
			switch {
			case newRows > 0 && oldRows > 0:
				return errTeamTablesBoth(fmt.Sprintf("migrate: team rows are in both %s and %s; restore a backup, or keep one of them, before starting", from, to))
			case newRows > 0:
				zlog.Info().Str("table", from).Msg("migrate: dropping an empty old team table; its rows are under the new name")
				if err := m.DropTable(from); err != nil {
					return err
				}
				continue
			}
			if err := m.DropTable(to); err != nil {
				return err
			}
		}
		zlog.Info().Str("from", from).Str("to", to).Msg("migrate: renaming a team table")
		if err := m.RenameTable(from, to); err != nil {
			return fmt.Errorf("rename %s to %s: %w", from, to, err)
		}
	}
	return nil
}

func tableRows(conn *gorm.DB, table string) (int64, error) {
	var n int64
	err := conn.Table(table).Count(&n).Error
	return n, err
}
