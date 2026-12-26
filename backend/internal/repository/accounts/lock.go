// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// MigrationLockKey is the Postgres advisory lock every instance holds while it
// migrates: "agentrq" in ASCII. Any constant would do, as long as it never
// changes, since instances of two releases must agree on it.
const MigrationLockKey int64 = 0x6167656e747271

// accountsLockKey is the Postgres advisory lock the accounts are held with.
// Any constant would do, as long as it never changes: instances of two
// releases must agree.
const accountsLockKey int64 = 0x6167656e74616363 // "agentacc" in ASCII

// holdWait is how long Hold waits for each of its locks on Postgres.
var holdWait = time.Minute

// Hold is addon.Host.LockAccounts: until tx ends, no account is created,
// changed or deleted on any instance. On SQLite it takes the database's one
// write lock, with a write that finds no row. On Postgres it takes the
// migration lock first, as an instance that migrates alters the users table it
// has just seen, and then locks the table too, as a release from before the
// accounts' lock takes none; ErrHeld when another session keeps one of them.
//
// What such a release deleted since this start, and root if it made it, is
// then recorded, before a mover takes the table away.
func Hold(tx *gorm.DB) error {
	if tx.Dialector.Name() == "postgres" {
		return holdPostgres(tx)
	}
	if err := tx.Model(&model.ServerRegion{}).Where("id = 0").UpdateColumn("id", 0).Error; err != nil {
		return err
	}
	there, err := hasTable(tx, addon.AccountsTable)
	if err != nil || !there {
		return err
	}
	return recordLate(tx)
}

func holdPostgres(tx *gorm.DB) error {
	zlog.Info().Dur("atMost", holdWait).Msg("accounts: holding them for a move; this waits for a migration under way, and for any session that has the users table open, such as a dump of the database")
	var was string
	if err := tx.Raw("SELECT current_setting('lock_timeout')").Scan(&was).Error; err != nil {
		return err
	}
	wait := func(timeout string) error {
		return tx.Exec("SELECT set_config('lock_timeout', ?, true)", timeout).Error
	}
	if err := wait(strconv.FormatInt(holdWait.Milliseconds(), 10)); err != nil {
		return err
	}
	there := false
	lock := func() error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", MigrationLockKey).Error; err != nil {
			return err
		}
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", accountsLockKey).Error; err != nil {
			return err
		}
		var err error
		if there, err = hasTable(tx, addon.AccountsTable); err != nil || !there {
			return err
		}
		return tx.Exec("LOCK TABLE users IN ACCESS EXCLUSIVE MODE").Error
	}
	if err := lock(); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "55P03" { // lock_not_available
			return fmt.Errorf("%w: %w", ErrHeld, err)
		}
		return err
	}
	// The mover's own statements wait as they did before.
	if err := wait(was); err != nil {
		return err
	}
	if !there {
		return nil
	}
	return recordLate(tx)
}

// recordLate keeps what is read from the users table alone.
func recordLate(tx *gorm.DB) error {
	if err := RecordDeletions(tx); err != nil {
		return err
	}
	return RecordRoot(tx)
}

// Share is what a change to an account takes before it touches the store, so
// it waits for Hold and Hold for it, but not for other changes. After it, never
// before: a change that held a row and then waited here would deadlock with a
// mover dropping the table. SQLite needs none: a write waits for the one
// before it to end.
func Share(tx *gorm.DB) error {
	if tx.Dialector.Name() != "postgres" {
		return nil
	}
	return tx.Exec("SELECT pg_advisory_xact_lock_shared(?)", accountsLockKey).Error
}
