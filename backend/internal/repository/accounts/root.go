// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"errors"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// withRoot is an add-on's store with root's account, which is no row of it.
type withRoot struct{ addon.Accounts }

// WithRoot is s with root's account, kept in model.RootAccount: there once it
// is made, and never changed. It takes no seat of a license: counted, it could
// put a full server over its limit.
func WithRoot(s addon.Accounts) addon.Accounts { return withRoot{s} }

// RootOnly is the store of a server whose accounts an add-on moved, and that
// runs without it: root's account and no other, with no sign-up.
func RootOnly() addon.Accounts { return withRoot{none{}} }

// RecordRoot keeps when root's account was made, from its row in the users
// table: at every start, so it is known once an add-on drops the table. Where
// the table is gone and nothing was kept, root was made now if it has a
// workspace, and is not made yet if it has none.
func RecordRoot(db *gorm.DB) error {
	there, err := hasTable(db, addon.AccountsTable)
	if err != nil {
		return err
	}
	var made []time.Time
	if there {
		err = db.Model(&model.User{}).Where("id = ?", rootaccount.ID).Pluck("created_at", &made).Error
	} else {
		var own []int64
		err = db.Model(&model.Workspace{}).Where("user_id = ?", rootaccount.ID).Limit(1).Pluck("id", &own).Error
		if len(own) > 0 {
			made = []time.Time{time.Now()}
		}
	}
	if err != nil || len(made) == 0 {
		return err
	}
	keep := clause.OnConflict{DoNothing: true}
	if there {
		keep = clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"created_at"})}
	}
	return db.Clauses(keep).Create(&model.RootAccount{ID: rootaccount.ID, CreatedAt: made[0]}).Error
}

// root is root's account; ErrNotFound until it is made.
func root(db *gorm.DB) (addon.Account, error) {
	var rows []model.RootAccount
	if err := db.Where("id = ?", rootaccount.ID).Limit(1).Find(&rows).Error; err != nil {
		return addon.Account{}, err
	}
	if len(rows) == 0 {
		return addon.Account{}, addon.ErrNotFound
	}
	made := rows[0].CreatedAt
	return addon.Account{ID: rootaccount.ID, CreatedAt: made, UpdatedAt: made, Email: rootaccount.Email, Name: rootaccount.Name}, nil
}

func isRoot(a addon.Account) bool {
	return a.ID == rootaccount.ID || strings.EqualFold(a.Email, rootaccount.Email)
}

func (s withRoot) Get(db *gorm.DB, id int64) (addon.Account, error) {
	if id == rootaccount.ID {
		return root(db)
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
	if len(others) == len(ids) {
		return as, nil
	}
	r, err := root(db)
	if errors.Is(err, addon.ErrNotFound) {
		return as, nil
	}
	return append(as, r), err
}

func (s withRoot) ByEmail(db *gorm.DB, email string) (addon.Account, error) {
	if email == rootaccount.Email {
		return root(db)
	}
	return s.Accounts.ByEmail(db, email)
}

func (s withRoot) ByEmailFold(db *gorm.DB, email string) (addon.Account, error) {
	if strings.EqualFold(email, rootaccount.Email) {
		return root(db)
	}
	return s.Accounts.ByEmailFold(db, email)
}

func (s withRoot) CountEmails(db *gorm.DB, emails []string) (int64, error) {
	others := slices.DeleteFunc(slices.Clone(emails), func(e string) bool { return e == rootaccount.Email })
	var n int64
	if len(others) < len(emails) {
		if err := db.Model(&model.RootAccount{}).Where("id = ?", rootaccount.ID).Count(&n).Error; err != nil {
			return 0, err
		}
	}
	if len(others) == 0 {
		return n, nil
	}
	known, err := s.Accounts.CountEmails(db, others)
	return n + known, err
}

// Create makes root's account when a is root's, id and address both: nobody
// else may have either.
func (s withRoot) Create(tx *gorm.DB, a addon.Account) error {
	if a.ID == rootaccount.ID && a.Email == rootaccount.Email {
		return tx.Create(&model.RootAccount{ID: a.ID, CreatedAt: a.CreatedAt}).Error
	}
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

func (s withRoot) Lock(tx *gorm.DB, id int64) error {
	if id == rootaccount.ID {
		return changed(tx.Model(&model.RootAccount{}).Where("id = ?", id).UpdateColumn("id", id))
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
