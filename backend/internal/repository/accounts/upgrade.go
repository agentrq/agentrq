// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

// The users table is where an earlier release kept the accounts of a server.
// What a server still does with it, at a start, is here, and only where it is
// there: nothing makes it or drops it. An older release can then be run again
// on it, and an add-on can move its rows out and drop it (lock.go).

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// hasUsersTable is whether the database has the table.
func hasUsersTable(db *gorm.DB) (bool, error) { return hasTable(db, addon.AccountsTable) }

// Upgrade adds to the users table what an older release's lacks, which an
// add-on's move and RecordDeletions read. It adds column by column, and never
// makes the table: an empty one would stop the start of an add-on that moved
// its accounts.
func Upgrade(db *gorm.DB) error {
	there, err := hasUsersTable(db)
	if err != nil || !there {
		return err
	}
	m, user := db.Migrator(), &model.User{}
	for _, field := range []string{"DeletedAt", "ClearedAt"} {
		if m.HasColumn(user, field) {
			continue
		}
		if err := m.AddColumn(user, field); err != nil {
			return err
		}
	}
	if m.HasIndex(user, deletedAtIndex) {
		return nil
	}
	return m.CreateIndex(user, deletedAtIndex)
}

// deletedAtIndex is model.User's index over deleted_at.
const deletedAtIndex = "idx_users_deleted_at"

// MoveRoot gives root's row in the users table rootaccount.ID, and answers
// the id it had; 0 when it has that id already, or there is no such row or
// table.
func MoveRoot(tx *gorm.DB) (int64, error) {
	there, err := hasUsersTable(tx)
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

// RecordRoot keeps when root's account was made, from its row in the users
// table: at every start, so it is known once an add-on drops the table. Where
// the table is gone and nothing was kept, root was made now if it has a
// workspace, and is not made yet if it has none.
func RecordRoot(db *gorm.DB) error {
	there, err := hasUsersTable(db)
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

// RecordDeletions keeps who was deleted in model.AccountDeletion, for the
// accounts deleted by a version that did not: at every start, so it is known
// once an add-on drops the users table.
func RecordDeletions(db *gorm.DB) error {
	there, err := hasUsersTable(db)
	if err != nil || !there {
		return err
	}
	return db.Exec("INSERT INTO account_deletions (user_id, deleted_at, cleared_at) " +
		"SELECT id, deleted_at, cleared_at FROM users WHERE deleted_at IS NOT NULL ON CONFLICT DO NOTHING").Error
}

// Kept is who has an account besides root that the server does not keep:
// Accounts of them, in the users table, or, when Moved, gone from it with the
// add-on that took them.
type Kept struct {
	Accounts int64
	Moved    bool
}

// Unused counts the accounts nobody can sign in to on a server no add-on keeps
// the accounts of. With the users table gone they are told by the workspaces
// they own.
func Unused(db *gorm.DB) (Kept, error) {
	there, err := hasUsersTable(db)
	if err != nil {
		return Kept{}, err
	}
	var k Kept
	if there {
		err = db.Model(&model.User{}).Where("id <> ?", rootaccount.ID).Count(&k.Accounts).Error
		return k, err
	}
	deleted := db.Model(&model.AccountDeletion{}).Select("user_id")
	err = db.Model(&model.Workspace{}).Where("user_id <> ? AND user_id NOT IN (?)", rootaccount.ID, deleted).
		Distinct("user_id").Count(&k.Accounts).Error
	k.Moved = k.Accounts > 0
	return k, err
}

// anyUser is the id of one account of the users table; none where it is not
// there or is empty.
func anyUser(db *gorm.DB) ([]int64, error) {
	there, err := hasUsersTable(db)
	if err != nil || !there {
		return nil, err
	}
	var ids []int64
	err = db.Model(&model.User{}).Limit(1).Pluck("id", &ids).Error
	return ids, err
}
