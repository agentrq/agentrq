// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
)

// AccountsTable is the table AccountsAddOn keeps the accounts in.
const AccountsTable = "addon_addontest_accounts"

// AccountsAddOn is an add-on that keeps the server's accounts in a table of
// its own, moving them there at its first start. A test turns it on beside the
// add-on it tests, to see that one work wherever the accounts are.
func AccountsAddOn() addon.AddOn {
	return addon.AddOn{
		Name: "addontest", Block: "addontest", Defaults: []byte("enabled: false\n"),
		Models: []any{&accountRow{}},
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{Accounts: Accounts{}}, MoveAccounts(h.DB(context.Background()), h.LockAccounts)
		},
	}
}

// MoveAccounts moves the accounts from the server's table to AccountsTable, in
// one transaction that begins with lock, and drops the server's; nothing when
// they were moved before.
func MoveAccounts(db *gorm.DB, lock func(tx *gorm.DB) error) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := lock(tx); err != nil {
			return err
		}
		if !tx.Migrator().HasTable(addon.AccountsTable) {
			return nil
		}
		if err := tx.Exec("INSERT INTO "+AccountsTable+" (id, created_at, updated_at, email, name, picture, deleted_at, cleared_at) "+
			"SELECT id, created_at, updated_at, email, name, picture, deleted_at, cleared_at FROM "+addon.AccountsTable+" WHERE id <> ?", addon.RootAccountID).Error; err != nil {
			return err
		}
		return tx.Migrator().DropTable(addon.AccountsTable)
	})
}

// accountRow is an account in AccountsTable. Its deleted_at is a plain time,
// so every query says whether it wants the deleted ones.
type accountRow struct {
	ID        int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt time.Time
	UpdatedAt time.Time
	Email     string `gorm:"type:varchar(255);uniqueIndex:idx_addon_addontest_accounts_email"`
	Name      string
	Picture   string
	DeletedAt *time.Time `gorm:"index:idx_addon_addontest_accounts_deleted_at"`
	ClearedAt *time.Time
}

func (accountRow) TableName() string { return AccountsTable }

// Accounts keeps the accounts in AccountsTable.
type Accounts struct{}

// Migrate makes the table.
func (Accounts) Migrate(db *gorm.DB) error { return db.AutoMigrate(&accountRow{}) }

func active(db *gorm.DB) *gorm.DB { return db.Model(&accountRow{}).Where("deleted_at IS NULL") }

func deleted(db *gorm.DB) *gorm.DB { return db.Model(&accountRow{}).Where("deleted_at IS NOT NULL") }

// Get is addon.Accounts.Get, and so on for the others.
func (Accounts) Get(db *gorm.DB, id int64) (addon.Account, error) {
	return first(active(db).Where("id = ?", id))
}

func (Accounts) List(db *gorm.DB, ids []int64) ([]addon.Account, error) {
	return list(active(db).Where("id IN ?", ids))
}

func (Accounts) ByEmail(db *gorm.DB, email string) (addon.Account, error) {
	return first(active(db).Where("email = ?", email))
}

func (Accounts) ByEmailFold(db *gorm.DB, email string) (addon.Account, error) {
	return first(active(db).Where("LOWER(email) = ?", strings.ToLower(email)))
}

func (Accounts) IDs(db *gorm.DB, after int64, limit int) ([]int64, error) {
	var ids []int64
	err := active(db).Where("id > ?", after).Order("id").Limit(limit).Pluck("id", &ids).Error
	return ids, err
}

func (Accounts) Count(db *gorm.DB) (int64, error) {
	var n int64
	err := active(db).Count(&n).Error
	return n, err
}

func (Accounts) CountEmails(db *gorm.DB, emails []string) (int64, error) {
	var n int64
	err := active(db).Where("LOWER(email) IN ?", emails).Distinct("LOWER(email)").Count(&n).Error
	return n, err
}

func (Accounts) Create(tx *gorm.DB, a addon.Account) error {
	row := accountRow(a)
	return tx.Create(&row).Error
}

func (Accounts) UpdateProfile(tx *gorm.DB, a addon.Account) error {
	return found(active(tx).Where("id = ?", a.ID).
		UpdateColumns(map[string]any{"email": a.Email, "name": a.Name, "picture": a.Picture, "updated_at": a.UpdatedAt}))
}

func (Accounts) Lock(tx *gorm.DB, id int64) error {
	return found(tx.Exec("UPDATE "+AccountsTable+" SET id = id WHERE id = ?", id))
}

func (Accounts) MarkDeleted(tx *gorm.DB, a addon.Account) error {
	return found(active(tx).Where("id = ?", a.ID).UpdateColumns(map[string]any{
		"email": a.Email, "name": a.Name, "picture": a.Picture, "updated_at": a.UpdatedAt, "deleted_at": a.DeletedAt,
	}))
}

func (Accounts) MarkCleared(tx *gorm.DB, a addon.Account) error {
	return found(deleted(tx).Where("id = ?", a.ID).UpdateColumns(map[string]any{"cleared_at": a.ClearedAt, "email": a.Email}))
}

func (Accounts) Deleted(db *gorm.DB, id int64) (addon.Account, error) {
	return first(deleted(db).Where("id = ?", id))
}

func (Accounts) DeletedSince(db *gorm.DB, since time.Time) ([]addon.Account, error) {
	return list(deleted(db).Where("deleted_at >= ?", since).Order("id"))
}

func first(q *gorm.DB) (addon.Account, error) {
	var row accountRow
	err := q.Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return addon.Account{}, addon.ErrNotFound
	}
	return addon.Account(row), err
}

func list(q *gorm.DB) ([]addon.Account, error) {
	var rows []accountRow
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	as := make([]addon.Account, len(rows))
	for i, row := range rows {
		as[i] = addon.Account(row)
	}
	return as, nil
}

// found is ErrNotFound for a write that found no row.
func found(res *gorm.DB) error {
	if res.Error == nil && res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return res.Error
}
