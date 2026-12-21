// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// accountImportBatch is how many rows of a kind one INSERT of an import
// writes, well under SQLite's limit on a statement's parameters.
const accountImportBatch = 100

type (
	// AccountImportIDs are the ids a file keeps, which the state says who
	// holds.
	AccountImportIDs struct {
		Tasks    []int64
		PanoDocs []int64
	}

	// AccountImportState is what of an account an import is checked
	// against.
	AccountImportState struct {
		// Last is the account's last import; nil when it has none.
		Last *model.AccountImport
		// Supervisor is the account's supervisor workspace; ID 0 when it has
		// none, and the file's comes in as a new one.
		Supervisor model.Workspace
		// Workspaces are all the account's.
		Workspaces []model.Workspace
		// Presets and Memories are all the account's.
		Presets  []model.Preset
		Memories []model.Memory
		// Settings are the account's stored settings.
		Settings []model.AccountSetting
		// Tasks are those of the file's task ids some row holds, the
		// account's or another's: only an account's own tell their
		// workspace.
		Tasks map[int64]AccountImportHeld
		// Runs are when each of the account's tasks among them had a
		// subtask made, as the scheduler keeps one a moment.
		Runs map[int64][]time.Time
		// PanoDocs are those of the file's doc ids some row holds.
		PanoDocs map[int64]AccountImportHeld
	}

	// AccountImportHeld is a row holding an id of the file: whether it is
	// the account's, and if so, the workspace it is in.
	AccountImportHeld struct {
		Mine        bool
		WorkspaceID int64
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
		// Last replaces the account's last import; nil writes none.
		Last *model.AccountImport
	}
)

// AccountImportState reads what of the account an import is checked
// against, for a check that writes nothing. ErrNotFound when there is no
// account.
func (r *repository) AccountImportState(ctx context.Context, userID int64, ids AccountImportIDs) (AccountImportState, error) {
	db := r.conn(ctx)
	if err := takeAccount(db, userID); err != nil {
		return AccountImportState{}, err
	}
	return accountImportState(db, userID, ids)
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
func (r *repository) ImportAccount(ctx context.Context, userID int64, ids AccountImportIDs, plan func(AccountImportState) (AccountImportRows, error)) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := takeAccount(tx.Clauses(clause.Locking{Strength: "UPDATE"}), userID); err != nil {
			return err
		}
		state, err := accountImportState(tx, userID, ids)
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
func accountImportState(db *gorm.DB, userID int64, ids AccountImportIDs) (AccountImportState, error) {
	state := AccountImportState{
		Workspaces: []model.Workspace{}, Presets: []model.Preset{}, Memories: []model.Memory{}, Settings: []model.AccountSetting{},
		Tasks: map[int64]AccountImportHeld{}, Runs: map[int64][]time.Time{}, PanoDocs: map[int64]AccountImportHeld{},
	}
	var last []model.AccountImport
	reads := []func() error{
		func() error { return db.Where("user_id = ?", userID).Limit(1).Find(&last).Error },
		func() error {
			return db.Omit("icon").Where("user_id = ?", userID).Order("created_at desc, id desc").Find(&state.Workspaces).Error
		},
		func() error {
			return db.Where("user_id = ?", userID).Order("workspace_id asc, name asc").Find(&state.Presets).Error
		},
		func() error {
			return db.Where("user_id = ?", userID).Order("workspace_id asc, name asc").Find(&state.Memories).Error
		},
		func() error { return db.Where("user_id = ?", userID).Order("name asc").Find(&state.Settings).Error },
		func() error { return heldIDs(db, &model.Task{}, true, userID, ids.Tasks, state.Tasks) },
		func() error { return heldIDs(db, &model.PanoDoc{}, false, userID, ids.PanoDocs, state.PanoDocs) },
		func() error { return taskRuns(db, userID, state.Tasks, state.Runs) },
	}
	for _, read := range reads {
		if err := read(); err != nil {
			return state, err
		}
	}
	if len(last) == 1 {
		state.Last = &last[0]
	}
	// The newest, as the server finds the supervisor everywhere else.
	for _, w := range state.Workspaces {
		if w.ArchivedAt == nil && w.Name == supervisorWorkspaceName {
			state.Supervisor = w
			break
		}
	}
	return state, nil
}

// heldIDs marks in held which of ids a row of table holds, and whether it
// is userID's, in what workspace when inWorkspace.
func heldIDs(db *gorm.DB, table any, inWorkspace bool, userID int64, ids []int64, held map[int64]AccountImportHeld) error {
	type row struct {
		ID          int64
		UserID      int64
		WorkspaceID int64
	}
	for chunk := range slices.Chunk(ids, accountImportBatch) {
		var rows []row
		q := db.Model(table).Select("id", "user_id")
		if inWorkspace {
			q = db.Model(table).Select("id", "user_id", "workspace_id")
		}
		err := q.Where("id IN ?", chunk).Find(&rows).Error
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.UserID == userID {
				held[r.ID] = AccountImportHeld{Mine: true, WorkspaceID: r.WorkspaceID}
			} else {
				held[r.ID] = AccountImportHeld{}
			}
		}
	}
	return nil
}

// taskRuns reads into runs when each of the account's tasks in held had a
// subtask made.
func taskRuns(db *gorm.DB, userID int64, held map[int64]AccountImportHeld, runs map[int64][]time.Time) error {
	var parents []int64
	for id, h := range held {
		if h.Mine {
			parents = append(parents, id)
		}
	}
	slices.Sort(parents)
	for chunk := range slices.Chunk(parents, accountImportBatch) {
		var rows []model.Task
		err := db.Select("parent_id", "created_at").Where("user_id = ? AND parent_id IN ?", userID, chunk).
			Order("parent_id asc, created_at asc").Find(&rows).Error
		if err != nil {
			return err
		}
		for _, t := range rows {
			runs[t.ParentID] = append(runs[t.ParentID], t.CreatedAt)
		}
	}
	return nil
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
	if rows.Last != nil {
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"exported_at", "key", "result", "updated_at"}),
		}).Create(rows.Last).Error
		if err != nil {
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
