// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// users keeps the accounts in the users table, root's row among them. It goes
// with the server's own sign-in through a provider.
type users struct{}

// Users is the store of a server no add-on keeps the accounts of.
func Users() addon.Accounts { return users{} }

func (users) Get(db *gorm.DB, id int64) (addon.Account, error) {
	return one(db.Where("id = ?", id))
}

func (users) List(db *gorm.DB, ids []int64) ([]addon.Account, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return all(db.Where("id IN ?", ids))
}

func (users) ByEmail(db *gorm.DB, email string) (addon.Account, error) {
	return one(db.Where("email = ?", email))
}

func (users) ByEmailFold(db *gorm.DB, email string) (addon.Account, error) {
	return one(db.Where("LOWER(email) = ?", strings.ToLower(email)))
}

func (users) Count(db *gorm.DB) (int64, error) {
	var n int64
	err := db.Model(&model.User{}).Count(&n).Error
	return n, err
}

func (users) CountEmails(db *gorm.DB, emails []string) (int64, error) {
	if len(emails) == 0 {
		return 0, nil
	}
	var n int64
	err := db.Model(&model.User{}).Where("LOWER(email) IN ?", emails).Distinct("LOWER(email)").Count(&n).Error
	return n, err
}

func (users) Create(tx *gorm.DB, a addon.Account) error {
	u := ToModel(a)
	return tx.Create(&u).Error
}

// UpdateProfile never uses Save: finding no row, it inserts one, so a sign-in
// under way while the account was deleted would bring it back, email and all.
func (users) UpdateProfile(tx *gorm.DB, a addon.Account) error {
	return changed(tx.Model(&model.User{}).Where("id = ?", a.ID).
		UpdateColumns(map[string]any{"email": a.Email, "name": a.Name, "picture": a.Picture, "updated_at": a.UpdatedAt}))
}

func (users) Lock(tx *gorm.DB, id int64) error {
	return changed(tx.Exec("UPDATE users SET id = id WHERE id = ?", id))
}

func (users) MarkDeleted(tx *gorm.DB, a addon.Account) error {
	return changed(tx.Model(&model.User{}).Where("id = ?", a.ID).UpdateColumns(map[string]any{
		"email": a.Email, "name": a.Name, "picture": a.Picture, "updated_at": a.UpdatedAt, "deleted_at": a.DeletedAt,
	}))
}

func (users) MarkCleared(tx *gorm.DB, a addon.Account) error {
	return changed(tx.Unscoped().Model(&model.User{}).Where("id = ? AND deleted_at IS NOT NULL", a.ID).
		UpdateColumns(map[string]any{"cleared_at": a.ClearedAt, "email": a.Email}))
}

func (users) Deleted(db *gorm.DB, id int64) (addon.Account, error) {
	return one(db.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", id))
}

func (users) DeletedSince(db *gorm.DB, since time.Time) ([]addon.Account, error) {
	return all(db.Unscoped().Where("deleted_at IS NOT NULL AND deleted_at >= ?", since).Order("id"))
}

func one(q *gorm.DB) (addon.Account, error) {
	var u model.User
	err := q.First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return addon.Account{}, addon.ErrNotFound
	}
	if err != nil {
		return addon.Account{}, err
	}
	return FromModel(u), nil
}

func all(q *gorm.DB) ([]addon.Account, error) {
	var us []model.User
	if err := q.Find(&us).Error; err != nil {
		return nil, err
	}
	as := make([]addon.Account, len(us))
	for i, u := range us {
		as[i] = FromModel(u)
	}
	return as, nil
}

// changed is ErrNotFound for a write that found no row.
func changed(res *gorm.DB) error {
	if res.Error == nil && res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return res.Error
}

// MoveRoot gives root's row in the users table rootaccount.ID, and answers
// the id it had; 0 when it has that id already, or there is no such row or
// table.
func MoveRoot(tx *gorm.DB) (int64, error) {
	there, err := hasTable(tx, addon.AccountsTable)
	if err != nil || !there {
		return 0, err
	}
	var first, root []model.User
	// Unscoped: a deleted account keeps its id.
	if err := tx.Unscoped().Where("id = ?", rootaccount.ID).Limit(1).Find(&first).Error; err != nil {
		return 0, err
	}
	if len(first) > 0 {
		if first[0].Email != rootaccount.Email {
			return 0, ErrRootIDTaken
		}
		return 0, nil
	}
	if err := tx.Where("email = ?", rootaccount.Email).Limit(1).Find(&root).Error; err != nil || len(root) == 0 {
		return 0, err
	}
	return root[0].ID, tx.Model(&model.User{}).Where("id = ?", root[0].ID).UpdateColumn("id", rootaccount.ID).Error
}
