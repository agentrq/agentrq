// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package accounts is where the server's accounts are kept, behind
// addon.Accounts: an add-on's own table, or nowhere but for root. The users
// table of an earlier release is only upgraded (upgrade.go) and locked for an
// add-on's move (lock.go): no other code names it (TestOnlyTheUpgradeNamesUsers).
package accounts

import (
	"sync/atomic"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Current is the store in use: RootOnly until Set.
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
	return RootOnly()
}

// Choose is the store of a server whose add-ons keep the accounts in kept, or
// that has none that does, when kept is nil: root alone then. ErrNotMoved when
// an add-on keeps them and the users table is still there: with both, the
// accounts left in it would be lost to their owners.
func Choose(db *gorm.DB, kept addon.Accounts) (addon.Accounts, error) {
	if kept == nil {
		return RootOnly(), nil
	}
	there, err := hasUsersTable(db)
	switch {
	case err != nil:
		return nil, err
	case there:
		return nil, ErrNotMoved
	}
	return WithRoot(kept), nil
}

// Any is whether anyone has an account here. It is asked before the add-ons
// are built, so it asks the users table where there is one, and else for a
// workspace, which each account gets with its first sign-in.
func Any(db *gorm.DB) (bool, error) {
	var ids []int64
	look := func(db *gorm.DB) error {
		var err error
		if ids, err = anyUser(db); err != nil || len(ids) > 0 {
			return err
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
