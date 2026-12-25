// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The Postgres advisory locks the accounts are held with. Any constants would
// do, as long as they never change: instances of two releases must agree.
const (
	accountsLockKey int64 = 0x6167656e74616363 // "agentacc" in ASCII
	rootLockKey     int64 = 0x6167656e74726f6f // "agentroo"
)

// Hold is addon.Host.LockAccounts: until tx ends, no account is created,
// changed or deleted on any instance.
func Hold(tx *gorm.DB) error { return hold(tx, accountsLockKey) }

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

// hold takes the lock until tx ends. On SQLite it takes the database's one
// write lock, with a write that finds no row.
func hold(tx *gorm.DB, key int64) error {
	if tx.Dialector.Name() != "postgres" {
		return tx.Model(&model.ServerRegion{}).Where("id = 0").UpdateColumn("id", 0).Error
	}
	return tx.Exec("SELECT pg_advisory_xact_lock(?)", key).Error
}
