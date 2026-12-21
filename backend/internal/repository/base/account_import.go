// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// accountImportBatch is how many rows of a kind one INSERT of an import
// writes, well under SQLite's limit on a statement's parameters.
const accountImportBatch = 100

type (
	// AccountImportState is what of an account an import is checked
	// against: its supervisor workspace, and what already lives where the
	// file's supervisor merges.
	AccountImportState struct {
		// Supervisor is the account's supervisor workspace; ID 0 when it has
		// none, and the file's comes in as a new one.
		Supervisor model.Workspace
		// Presets are the account's own presets and its supervisor's.
		Presets []model.Preset
		// Memories are the account's own memories and its supervisor's.
		Memories []model.Memory
		// Settings are the account's stored settings.
		Settings []model.AccountSetting
	}

	// AccountImportRows are the rows an import writes, every one new and
	// the account's; Settings replace the account's groups of the same
	// name.
	AccountImportRows struct {
		Workspaces []model.Workspace
		Tasks      []model.Task
		// Transitions start each task's history.
		Transitions []model.TaskStateTransition
		Messages    []model.Message
		Memories    []model.Memory
		Presets     []model.Preset
		PanoDocs    []model.PanoDoc
		Settings    []model.AccountSetting
	}
)

// AccountImportState reads what of the account an import is checked
// against, for a check that writes nothing. ErrNotFound when there is no
// account.
func (r *repository) AccountImportState(ctx context.Context, userID int64) (AccountImportState, error) {
	db := r.conn(ctx)
	if err := takeAccount(db, userID); err != nil {
		return AccountImportState{}, err
	}
	return accountImportState(db, userID)
}

// takeAccount reads the account's row on db, ErrNotFound when there is none.
func takeAccount(db *gorm.DB, userID int64) error {
	var user model.User
	err := db.Select("id").Where("id = ?", userID).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}

// ImportAccount holds the account's row, so two imports into it run one
// after the other, reads its AccountImportState, and writes the rows plan
// makes of it, all in one transaction: an error from plan is ImportAccount's,
// as it is, and nothing is written. ErrNotFound when there is no account.
func (r *repository) ImportAccount(ctx context.Context, userID int64, plan func(AccountImportState) (AccountImportRows, error)) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := takeAccount(tx.Clauses(clause.Locking{Strength: "UPDATE"}), userID); err != nil {
			return err
		}
		state, err := accountImportState(tx, userID)
		if err != nil {
			return err
		}
		rows, err := plan(state)
		if err != nil {
			return err
		}
		return writeAccountImport(tx, rows)
	})
}

// accountImportState reads it on db, the transaction's or not.
func accountImportState(db *gorm.DB, userID int64) (AccountImportState, error) {
	var state AccountImportState
	// The newest, as the server finds the supervisor everywhere else.
	var supervisors []model.Workspace
	err := db.Where("user_id = ? AND archived_at IS NULL AND name = ?", userID, supervisorWorkspaceName).
		Order("created_at desc").Limit(1).Find(&supervisors).Error
	if err != nil {
		return state, err
	}
	if len(supervisors) == 1 {
		state.Supervisor = supervisors[0]
	}
	workspaces := []int64{0, state.Supervisor.ID}
	state.Presets = []model.Preset{}
	if err := db.Where("user_id = ? AND workspace_id IN ?", userID, workspaces).Order("workspace_id asc, name asc").Find(&state.Presets).Error; err != nil {
		return state, err
	}
	state.Memories = []model.Memory{}
	if err := db.Where("user_id = ? AND workspace_id IN ?", userID, workspaces).Order("workspace_id asc, name asc").Find(&state.Memories).Error; err != nil {
		return state, err
	}
	state.Settings = []model.AccountSetting{}
	err = db.Where("user_id = ?", userID).Order("name asc").Find(&state.Settings).Error
	return state, err
}

// writeAccountImport inserts rows on tx, parents before what names them.
func writeAccountImport(tx *gorm.DB, rows AccountImportRows) error {
	inserts := []func() error{
		func() error { return createInBatches(tx, rows.Workspaces) },
		func() error { return createInBatches(tx, rows.Tasks) },
		func() error { return createInBatches(tx, rows.Transitions) },
		func() error { return createInBatches(tx, rows.Messages) },
		func() error { return createInBatches(tx, rows.Memories) },
		func() error { return createInBatches(tx, rows.Presets) },
		func() error { return createInBatches(tx, rows.PanoDocs) },
	}
	for _, insert := range inserts {
		if err := insert(); err != nil {
			return err
		}
	}
	for _, s := range rows.Settings {
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "name"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).Create(&s).Error
		if err != nil {
			return err
		}
	}
	return nil
}

// createInBatches inserts rows, a batch at a time; none is no INSERT.
func createInBatches[T any](tx *gorm.DB, rows []T) error {
	if len(rows) == 0 {
		return nil
	}
	return tx.CreateInBatches(rows, accountImportBatch).Error
}
