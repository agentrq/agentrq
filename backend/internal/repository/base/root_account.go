// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"fmt"
	"slices"
	"strings"
	"time"

	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
)

// ErrRootIDTaken stops a start on a database where another account has
// root's id, which no server gives out.
const ErrRootIDTaken err = "account id 1 is the root account's, but another account in the users table has it: before starting, restore a backup from before that, or follow \"The root account's id\" in the production setup guide"

// namesAccount is whether a column holds an account's id, by its name. A
// test fails on an id column that neither this nor its own list knows.
func namesAccount(f *schema.Field) bool {
	return f.DataType == schema.Int && (f.DBName == "user_id" || strings.HasSuffix(f.DBName, "_user_id"))
}

// NamesAccounts is whether a column of models' tables holds an account's id.
func NamesAccounts(conn *gorm.DB, models []any) (bool, error) {
	for _, m := range models {
		stmt := &gorm.Statement{DB: conn}
		if err := stmt.Parse(m); err != nil {
			return false, err
		}
		if slices.ContainsFunc(stmt.Schema.Fields, namesAccount) {
			return true, nil
		}
	}
	return false, nil
}

// MoveRootAccount gives the server's root account rootaccount.ID when it has
// another id: every column of the server's tables that names it, then the
// add-ons' by their hooks, with the move on record, all in one transaction.
// It changes nothing when root has that id already, or there is no root yet.
// It runs under the migration lock, once every table is up to date.
//
// Files stay where they are: the rows that name them hold their whole key.
func MoveRootAccount(conn *gorm.DB) error {
	ctx, done := addon.WithAfterCommit(conn.Statement.Context)
	err := conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var first, root []model.User
		// Unscoped: a deleted account keeps its id.
		if err := tx.Unscoped().Where("id = ?", rootaccount.ID).Limit(1).Find(&first).Error; err != nil {
			return err
		}
		if len(first) > 0 {
			if first[0].Email != rootaccount.Email {
				return ErrRootIDTaken
			}
			return nil
		}
		if err := tx.Where("email = ?", rootaccount.Email).Limit(1).Find(&root).Error; err != nil || len(root) == 0 {
			return err
		}
		oldID := root[0].ID
		zlog.Info().Int64("from", oldID).Int64("to", rootaccount.ID).Msg("migrate: moving the root account to its fixed id; an instance of an older version that still runs must be stopped, as what it writes for root is lost")
		if err := tx.Model(&model.User{}).Where("id = ?", oldID).UpdateColumn("id", rootaccount.ID).Error; err != nil {
			return err
		}
		if err := freeTakenKeys(tx, oldID, rootaccount.ID); err != nil {
			return err
		}
		if err := moveAccountRows(tx, model.Migrated(), oldID, rootaccount.ID); err != nil {
			return err
		}
		if err := rekeyAgentNotes(tx, rootaccount.ID); err != nil {
			return inTable(tx, &model.AgentNote{}, err)
		}
		// Over the record of an earlier move from the same id, which only a
		// hand edit brings back.
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&model.AccountIDReset{OldID: oldID, NewID: rootaccount.ID, ResetAt: time.Now().UTC()}).Error; err != nil {
			return inTable(tx, &model.AccountIDReset{}, err)
		}
		if err := Hooks().AccountIDReset(tx, oldID, rootaccount.ID); err != nil {
			return fmt.Errorf("an add-on's tables: %w", err)
		}
		return nil
	})
	done(err)
	return err
}

// moveAccountRows moves every column of models' tables that names the
// account oldID to newID. UpdateColumn leaves updated_at alone, so nothing
// reorders.
func moveAccountRows(tx *gorm.DB, models []any, oldID, newID int64) error {
	for _, m := range models {
		stmt := &gorm.Statement{DB: tx}
		if err := stmt.Parse(m); err != nil {
			return err
		}
		for _, f := range stmt.Schema.Fields {
			if !namesAccount(f) {
				continue
			}
			column := f.DBName
			if err := tx.Unscoped().Model(freshModel(m)).Where(map[string]any{column: oldID}).UpdateColumn(column, newID).Error; err != nil {
				return fmt.Errorf("%s: %w", stmt.Schema.Table, err)
			}
		}
	}
	return nil
}

// rekeyAgentNotes files the account's notes under its id now, which a note's
// own id is made of, and points its tasks at them.
func rekeyAgentNotes(tx *gorm.DB, userID int64) error {
	var ids []int64
	if err := tx.Model(&model.AgentNote{}).Where("user_id = ?", userID).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		var note model.AgentNote
		if err := tx.Where("id = ?", id).Take(&note).Error; err != nil {
			return err
		}
		newID := model.AgentNoteID(userID, note.Text)
		if newID == id {
			continue
		}
		// The account has this note already when it wrote the same under
		// both ids: its tasks are pointed at that one.
		var held int64
		if err := tx.Model(&model.AgentNote{}).Where("id = ?", newID).Count(&held).Error; err != nil {
			return err
		}
		if held > 0 {
			if err := tx.Where("id = ?", id).Delete(&model.AgentNote{}).Error; err != nil {
				return err
			}
		} else if err := tx.Model(&model.AgentNote{}).Where("id = ?", id).UpdateColumn("id", newID).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Task{}).Where("user_id = ? AND agent_note_id = ?", userID, id).UpdateColumn("agent_note_id", newID).Error; err != nil {
			return err
		}
	}
	return nil
}
