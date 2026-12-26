// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package accounts is where the server's accounts are kept, behind
// addon.Accounts: the users table, an add-on's own, or nowhere but for root.
// No other package names the users table (TestOnlyTheStoreNamesUsers).
package accounts

import (
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// Current is the store in use: the users table until Set.
type Current struct {
	store atomic.Pointer[addon.Accounts]
}

// Set has s be the store in use.
func (c *Current) Set(s addon.Accounts) { c.store.Store(&s) }

// Store is the store in use.
func (c *Current) Store() addon.Accounts {
	if s := c.store.Load(); s != nil {
		return *s
	}
	return Users()
}

// Choose is the store of a server whose add-ons keep the accounts in kept, or
// that has none that does, when kept is nil: the users table then, or root
// alone once an add-on moved the accounts out of it. ErrNotMoved when an
// add-on keeps them and the table is still there: with both, the accounts left
// in it would be lost to their owners.
func Choose(db *gorm.DB, kept addon.Accounts) (addon.Accounts, error) {
	there, err := hasTable(db, addon.AccountsTable)
	switch {
	case err != nil:
		return nil, err
	case kept != nil && there:
		return nil, ErrNotMoved
	case kept != nil:
		return WithRoot(kept), nil
	case there:
		return Users(), nil
	}
	return RootOnly(), nil
}

// Migrate brings the users table up to date, or makes it in a new database. One
// an add-on dropped, moving the accounts, is never made again: an empty table
// would give everybody a second account. Call it before the other tables are
// made: they are how a new database is told from one whose accounts moved.
func Migrate(db *gorm.DB) error {
	there, err := hasTable(db, addon.AccountsTable)
	if err != nil {
		return err
	}
	if !there {
		moved, err := hasTable(db, "workspaces")
		if err != nil || moved {
			return err
		}
	}
	return db.AutoMigrate(&model.User{})
}

// RecordDeletions keeps who was deleted in model.AccountDeletion, for the
// accounts deleted by a version that did not: at every start, so it is known
// once an add-on drops the users table.
func RecordDeletions(db *gorm.DB) error {
	there, err := hasTable(db, addon.AccountsTable)
	if err != nil || !there {
		return err
	}
	return db.Exec("INSERT INTO account_deletions (user_id, deleted_at, cleared_at) " +
		"SELECT id, deleted_at, cleared_at FROM users WHERE deleted_at IS NOT NULL ON CONFLICT DO NOTHING").Error
}

// HasRoot is whether root's account is a row of s, not the server's own.
func HasRoot(s addon.Accounts) bool { return s == Users() }

// Others counts the accounts of the users table besides root's.
func Others(db *gorm.DB) (int64, error) {
	var n int64
	err := db.Model(&model.User{}).Where("id <> ?", rootaccount.ID).Count(&n).Error
	return n, err
}

// Any is whether anyone has an account here. It is asked before the add-ons
// are built, so once they moved the accounts it asks for a workspace, which
// each account gets with its first sign-in.
func Any(db *gorm.DB) (bool, error) {
	var ids []int64
	look := func(db *gorm.DB) error {
		there, err := hasTable(db, addon.AccountsTable)
		if err != nil {
			return err
		}
		if there {
			return db.Model(&model.User{}).Limit(1).Pluck("id", &ids).Error
		}
		return db.Model(&model.Workspace{}).Limit(1).Pluck("id", &ids).Error
	}
	var err error
	// A transaction on SQLite takes the one write lock, for two reads.
	if db.Dialector.Name() != "postgres" {
		err = look(db)
	} else {
		err = db.Transaction(func(tx *gorm.DB) error {
			// Or a mover drops the table between the look and the read.
			if err := Share(tx); err != nil {
				return err
			}
			return look(tx)
		})
	}
	return len(ids) > 0, err
}

// hasTable is whether the database has the table. Unlike gorm's HasTable it
// tells a query that failed from a table that is not there: taking one for the
// other would leave everybody but root without an account.
func hasTable(db *gorm.DB, name string) (bool, error) {
	query := "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?"
	if db.Dialector.Name() == "postgres" {
		query = "SELECT count(*) FROM information_schema.tables WHERE table_schema = CURRENT_SCHEMA() AND table_name = ?"
	}
	var n int64
	err := db.Raw(query, name).Scan(&n).Error
	return n > 0, err
}

// ToModel is an account as the repository's callers read it.
func ToModel(a addon.Account) model.User {
	u := model.User{ID: a.ID, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt, Email: a.Email, Name: a.Name, Picture: a.Picture, ClearedAt: a.ClearedAt}
	if a.DeletedAt != nil {
		u.DeletedAt = gorm.DeletedAt{Time: *a.DeletedAt, Valid: true}
	}
	return u
}

// FromModel is u as a store takes it.
func FromModel(u model.User) addon.Account {
	a := addon.Account{ID: u.ID, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt, Email: u.Email, Name: u.Name, Picture: u.Picture, ClearedAt: u.ClearedAt}
	if u.DeletedAt.Valid {
		at := u.DeletedAt.Time
		a.DeletedAt = &at
	}
	return a
}
