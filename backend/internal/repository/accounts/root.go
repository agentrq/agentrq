// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// withRoot is an add-on's store with root's account, which is no row of it.
type withRoot struct{ addon.Accounts }

// WithRoot is s with root's account, always there and never changed. It takes
// no seat of a license: counted, it could put a full server over its limit.
func WithRoot(s addon.Accounts) addon.Accounts { return withRoot{s} }

// RootOnly is the store of a server whose accounts an add-on moved, and that
// runs without it: root's account and no other, with no sign-up.
func RootOnly() addon.Accounts { return withRoot{none{}} }

// root is the account, with no CreatedAt: how a caller tells it from a row.
func root() addon.Account {
	return addon.Account{ID: rootaccount.ID, Email: rootaccount.Email, Name: rootaccount.Name}
}

func isRoot(a addon.Account) bool {
	return a.ID == rootaccount.ID || strings.EqualFold(a.Email, rootaccount.Email)
}

func (s withRoot) Get(db *gorm.DB, id int64) (addon.Account, error) {
	if id == rootaccount.ID {
		return root(), nil
	}
	return s.Accounts.Get(db, id)
}

func (s withRoot) List(db *gorm.DB, ids []int64) ([]addon.Account, error) {
	others := slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return id == rootaccount.ID })
	var as []addon.Account
	if len(others) > 0 {
		var err error
		if as, err = s.Accounts.List(db, others); err != nil {
			return nil, err
		}
	}
	if len(others) < len(ids) {
		as = append(as, root())
	}
	return as, nil
}

func (s withRoot) ByEmail(db *gorm.DB, email string) (addon.Account, error) {
	if email == rootaccount.Email {
		return root(), nil
	}
	return s.Accounts.ByEmail(db, email)
}

func (s withRoot) ByEmailFold(db *gorm.DB, email string) (addon.Account, error) {
	if strings.EqualFold(email, rootaccount.Email) {
		return root(), nil
	}
	return s.Accounts.ByEmailFold(db, email)
}

func (s withRoot) CountEmails(db *gorm.DB, emails []string) (int64, error) {
	others := slices.DeleteFunc(slices.Clone(emails), func(e string) bool { return e == rootaccount.Email })
	var n int64
	if len(others) < len(emails) {
		n = 1
	}
	if len(others) == 0 {
		return n, nil
	}
	known, err := s.Accounts.CountEmails(db, others)
	return n + known, err
}

func (s withRoot) Create(tx *gorm.DB, a addon.Account) error {
	if isRoot(a) {
		return ErrRootAccount
	}
	return s.Accounts.Create(tx, a)
}

func (s withRoot) UpdateProfile(tx *gorm.DB, a addon.Account) error {
	if isRoot(a) {
		return ErrRootAccount
	}
	return s.Accounts.UpdateProfile(tx, a)
}

// Lock holds root's account with a lock of its own, having no row to hold.
func (s withRoot) Lock(tx *gorm.DB, id int64) error {
	if id == rootaccount.ID {
		return hold(tx, rootLockKey)
	}
	return s.Accounts.Lock(tx, id)
}

func (s withRoot) MarkDeleted(tx *gorm.DB, a addon.Account) error {
	if a.ID == rootaccount.ID {
		return ErrRootAccount
	}
	return s.Accounts.MarkDeleted(tx, a)
}

func (s withRoot) Deleted(db *gorm.DB, id int64) (addon.Account, error) {
	if id == rootaccount.ID {
		return addon.Account{}, addon.ErrNotFound
	}
	return s.Accounts.Deleted(db, id)
}

// none keeps no accounts, and takes none.
type none struct{}

func (none) Get(*gorm.DB, int64) (addon.Account, error)      { return addon.Account{}, addon.ErrNotFound }
func (none) List(*gorm.DB, []int64) ([]addon.Account, error) { return nil, nil }
func (none) ByEmail(*gorm.DB, string) (addon.Account, error) {
	return addon.Account{}, addon.ErrNotFound
}
func (none) ByEmailFold(*gorm.DB, string) (addon.Account, error) {
	return addon.Account{}, addon.ErrNotFound
}
func (none) Count(*gorm.DB) (int64, error)                 { return 0, nil }
func (none) CountEmails(*gorm.DB, []string) (int64, error) { return 0, nil }
func (none) Create(*gorm.DB, addon.Account) error          { return dataerr.ErrNoSignUp }
func (none) UpdateProfile(*gorm.DB, addon.Account) error   { return addon.ErrNotFound }
func (none) Lock(*gorm.DB, int64) error                    { return addon.ErrNotFound }
func (none) MarkDeleted(*gorm.DB, addon.Account) error     { return addon.ErrNotFound }
func (none) MarkCleared(*gorm.DB, addon.Account) error     { return addon.ErrNotFound }
func (none) Deleted(*gorm.DB, int64) (addon.Account, error) {
	return addon.Account{}, addon.ErrNotFound
}
func (none) DeletedSince(*gorm.DB, time.Time) ([]addon.Account, error) {
	return nil, nil
}
