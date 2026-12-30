// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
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
		// Starting are those of Tasks that the file has publish an event.
		Starting []int64
		// FileTasks, FileMessages and FileDocs are what the file has files for.
		FileTasks    []int64
		FileMessages map[model.AccountImportMessageKey]bool
		FileDocs     []int64
	}

	// AccountImportRun is one import, or, when it is only a Check, one tried
	// and rolled back.
	AccountImportRun struct {
		// UserID is the account, PersonID who asked: the settings are theirs.
		UserID   int64
		PersonID int64
		IDs      AccountImportIDs
		// Check writes only what add-ons are asked about, the workspaces,
		// docs, events, workflows and skills, for their hooks to refuse now what they would refuse then,
		// and rolls it all back.
		Check bool
		// Plan makes the rows of the state read under the account's lock.
		Plan func(model.AccountImportState) (model.AccountImportRows, error)
		// Finish runs once the rows are written, on the same transaction, for
		// the add-ons' sections.
		Finish func(Tx) error
	}
)

// ErrNoAccount is an import into an account that is gone. It is ErrNotFound
// too, which alone may be anything else that is missing.
const ErrNoAccount err = "the account is gone"

// errRolledBack rolls a check back.
const errRolledBack err = "an account import's check is rolled back"

// ImportAccount holds the account, so two imports into it run one after the
// other and it is not deleted meanwhile, reads its AccountImportState, and
// writes the rows run's Plan makes of it, all in one transaction: an error of
// Plan, Finish or an add-on's hook is ImportAccount's, as it is, and nothing is
// written. ErrNoAccount when there is no account; an ErrCommit may be written.
func (r *repository) ImportAccount(ctx context.Context, run AccountImportRun) error {
	var written bool
	err := r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		// Before the account, as whoever notes that they left does.
		by, err := withLeft(tx, run.UserID, people{created: run.PersonID})
		if err != nil {
			return err
		}
		if err := r.lockAccount(tx, run.UserID); err != nil {
			return err
		}
		// The workspaces what comes in may land in: none is deleted, merged or
		// given another id meanwhile, and their settings may still change.
		var held []int64
		err = tx.Model(&model.Workspace{}).Clauses(clause.Locking{Strength: "KEY SHARE"}).
			Where("user_id = ?", run.UserID).Order("id asc").Pluck("id", &held).Error
		if err != nil {
			return err
		}
		state, err := accountImportState(tx, run.UserID, run.PersonID, run.IDs)
		if err != nil {
			return err
		}
		state.PersonLeft = by.gone
		rows, err := run.Plan(state)
		if err != nil {
			return err
		}
		if run.Check {
			rows = model.AccountImportRows{Workspaces: rows.Workspaces, PanoDocs: rows.PanoDocs, Events: rows.Events, Workflows: rows.Workflows, Skills: rows.Skills}
		}
		if err := writeAccountImport(tx, rows); err != nil {
			return err
		}
		err = run.Finish(tx)
		switch {
		case err != nil:
			return err
		case run.Check:
			return errRolledBack
		}
		if rows.TargetTriggers != nil {
			if err := createInBatches(tx, slices.Values(rows.TargetTriggers())); err != nil {
				return err
			}
		}
		if rows.Last == nil {
			written = true
			return nil
		}
		last := rows.Last()
		err = tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"exported_at", "sections", "job_id", "result", "held", "imported_at"}),
		}).Create(&last).Error
		written = err == nil
		return err
	})
	if errors.Is(err, errRolledBack) {
		return nil
	}
	return r.inDoubt(ctx, err, written)
}

// lockAccount holds an account until tx ends, ErrNoAccount when it is gone.
func (r *repository) lockAccount(tx *gorm.DB, userID int64) error {
	err := r.accounts().Lock(tx, userID)
	if err == nil {
		_, err = r.accounts().Get(tx, userID)
	}
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: %w", ErrNoAccount, err)
	}
	return err
}

// accountImportState reads it on db, the transaction's or not.
func accountImportState(db *gorm.DB, userID, personID int64, ids AccountImportIDs) (model.AccountImportState, error) {
	state := model.AccountImportState{
		Workspaces: []model.Workspace{}, Presets: []model.Preset{}, Memories: []model.Memory{}, Settings: []model.AccountSetting{},
		Tasks: map[int64]model.AccountImportHeld{}, Runs: map[int64][]time.Time{}, PanoDocs: map[int64]model.AccountImportHeld{},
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
		func() error {
			return db.Where("user_id = ?", personID).Order("name asc").Find(&state.Settings).Error
		},
		func() error { return heldIDs(db, &model.Task{}, true, userID, ids.Tasks, state.Tasks) },
		func() error { return heldIDs(db, &model.PanoDoc{}, false, userID, ids.PanoDocs, state.PanoDocs) },
		func() (err error) {
			state.Starting, err = startingTasks(db, userID, ids.Starting)
			return err
		},
		func() error { return taskRuns(db, userID, state.Tasks, state.Runs) },
		func() error { return db.Where("user_id = ?", userID).Order("id asc").Find(&state.Events).Error },
		func() error {
			return db.Omit("description", "layout").Where("user_id = ?", userID).Order("id asc").Find(&state.Workflows).Error
		},
		func() error {
			return db.Model(&model.EventTrigger{}).Where("user_id = ?", userID).Order("id asc").Pluck("id", &state.Triggers).Error
		},
		func() error {
			return db.Select("id", "name").Where("user_id = ? AND workspace_id = ?", userID, accountSkill).Order("name asc").Find(&state.Skills).Error
		},
		func() (err error) {
			state.Files, err = accountImportFilesHere(db, userID, ids, state)
			return err
		},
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
		if w.ArchivedAt == nil && w.IsSupervisor() {
			state.Supervisor = w
			break
		}
	}
	return state, nil
}

// heldIDs marks in held which of ids a row of table holds, and whether it
// is userID's, in what workspace when inWorkspace, or an account's whose data
// is still being deleted.
func heldIDs(db *gorm.DB, table any, inWorkspace bool, userID int64, ids []int64, held map[int64]model.AccountImportHeld) error {
	type row struct {
		ID           int64
		UserID       int64
		WorkspaceID  int64
		Status       string
		CronSchedule string
	}
	for chunk := range slices.Chunk(ids, accountImportBatch) {
		var rows []row
		q := db.Model(table).Select("id", "user_id")
		if inWorkspace {
			q = db.Model(table).Select("id", "user_id", "workspace_id", "status", "cron_schedule")
		}
		err := q.Where("id IN ?", chunk).Find(&rows).Error
		if err != nil {
			return err
		}
		others := map[int64]bool{}
		for _, r := range rows {
			if r.UserID != userID {
				others[r.UserID] = false
			}
		}
		var leaving []int64
		if len(others) > 0 {
			err := db.Model(&model.AccountDeletion{}).Where("user_id IN ?", slices.Collect(maps.Keys(others))).Pluck("user_id", &leaving).Error
			if err != nil {
				return err
			}
		}
		for _, id := range leaving {
			others[id] = true
		}
		for _, r := range rows {
			if r.UserID == userID {
				held[r.ID] = model.AccountImportHeld{Mine: true, WorkspaceID: r.WorkspaceID, Status: r.Status, CronSchedule: r.CronSchedule}
			} else {
				held[r.ID] = model.AccountImportHeld{Leaving: others[r.UserID]}
			}
		}
	}
	return nil
}

// startingTasks are those of ids that are userID's, as
// model.AccountImportState has them.
func startingTasks(db *gorm.DB, userID int64, ids []int64) ([]model.Task, error) {
	var out []model.Task
	for chunk := range slices.Chunk(ids, accountImportBatch) {
		var rows []model.Task
		err := db.Select("id", "title", "status", "cron_schedule", "workspace_id", "updated_at", "event_id", "workflow_id").
			Where("user_id = ? AND id IN ?", userID, chunk).Find(&rows).Error
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// startTasks has each of tasks start what it says when it is done, as whose
// change it says it is. It leaves updated_at alone: the dates stay those of
// the old server. ErrVersionConflict when one was changed since it was read,
// or is gone.
func startTasks(tx *gorm.DB, tasks []model.Task) error {
	for chunk := range slices.Chunk(tasks, accountImportBatch) {
		ids := make([]int64, 0, len(chunk))
		for _, t := range chunk {
			ids = append(ids, t.ID)
		}
		var rows []model.Task
		err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id", "status", "updated_at", "event_id", "workflow_id").
			Where("user_id = ? AND id IN ?", chunk[0].UserID, ids).Order("id asc").Find(&rows).Error
		if err != nil {
			return err
		}
		now := make(map[int64]model.Task, len(rows))
		for _, t := range rows {
			now[t.ID] = t
		}
		for _, t := range chunk {
			if n, there := now[t.ID]; !there || n.Status != t.Status || !n.UpdatedAt.Equal(t.UpdatedAt) || n.EventID != 0 || n.WorkflowID != 0 {
				return ErrVersionConflict
			}
			err := tx.Model(&model.Task{}).Where("id = ? AND user_id = ?", t.ID, t.UserID).
				Select("CompletionTriggerType", "EventID", "WorkflowID", "WorkflowDepth", "TriggerID", "ChangedForUserID").UpdateColumns(&t).Error
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// setWorkspaces changes the settings of workspaces, and of their forks.
// ErrVersionConflict when one was changed since it was read.
func setWorkspaces(tx *gorm.DB, workspaces []model.AccountImportSettings) error {
	for _, w := range workspaces {
		var now model.Workspace
		err := owned(w.ID, w.UserID)(tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})).Select("id", "updated_at").Take(&now).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !now.UpdatedAt.Equal(w.UpdatedAt) {
			return ErrVersionConflict
		}
		w.UpdatedAt = time.Now()
		if _, err := updateWorkspace(tx, w.Workspace, w.Columns); err != nil {
			return err
		}
	}
	return nil
}

// taskRuns reads into runs when each of the account's tasks in held had a
// subtask made.
func taskRuns(db *gorm.DB, userID int64, held map[int64]model.AccountImportHeld, runs map[int64][]time.Time) error {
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

// writeAccountImport writes rows on tx, parents before what names them, and
// tells the add-ons' ObjectCreated hooks of each workspace, event, workflow,
// skill and doc.
func writeAccountImport(tx *gorm.DB, rows model.AccountImportRows) error {
	steps := []func() error{
		// Before any task: who starts one holds its workspace first, then it.
		func() error { return setWorkspaces(tx, rows.WorkspaceSettings) },
		func() error {
			for _, w := range rows.Workspaces {
				if err := importWorkspace(tx, w); err != nil {
					return err
				}
			}
			return nil
		},
		func() error {
			return createInBatches(tx, slices.Values(rows.Events), func(e model.Event) error { return objectCreated(tx, addon.ObjectEvent, e.ID, e.UserID) })
		},
		func() error {
			return createInBatches(tx, slices.Values(rows.Workflows), func(w model.Workflow) error { return objectCreated(tx, addon.ObjectWorkflow, w.ID, w.UserID) })
		},
		func() error { return createInBatches(tx, rows.Triggers) },
		func() error { return createInBatches(tx, rows.WorkflowSteps) },
		func() error {
			return createInBatches(tx, slices.Values(rows.Skills), func(s model.Skill) error { return objectCreated(tx, addon.ObjectSkill, s.ID, s.UserID) })
		},
		func() error { return createInBatches(tx, rows.SkillFiles) },
		func() error { return createInBatches(tx, rows.WorkspaceSkills) },
		func() error { return createInBatches(tx, rows.Tasks) },
		func() error { return startTasks(tx, rows.TaskStarts) },
		func() error { return createInBatches(tx, rows.Transitions) },
		func() error { return createInBatches(tx, rows.Messages) },
		func() error { return createInBatches(tx, rows.Memories) },
		func() error { return createInBatches(tx, rows.Presets) },
		func() error {
			return createInBatches(tx, rows.PanoDocs, func(d model.PanoDoc) error { return objectCreated(tx, addon.ObjectPano, d.ID, d.UserID) })
		},
		func() error { return createInBatches(tx, rows.TaskBlockers) },
		func() error { return createInBatches(tx, rows.PanoDocTasks) },
		func() error { return waitForFiles(tx, rows.Files) },
		func() error {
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
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// importWorkspace inserts w: a fork with its parent's settings, held as
// CreateWorkspace does.
func importWorkspace(tx *gorm.DB, w model.Workspace) error {
	if w.ForkOfID != 0 {
		parent, err := lockWorkspace(tx, w.ForkOfID, w.UserID)
		if err != nil {
			return err
		}
		w.TakeForkSettings(parent)
	}
	clearContext := w.ClearContextDefault
	if err := tx.Create(&w).Error; err != nil {
		return err
	}
	if !clearContext {
		// At the insert a false reads as unset, which is the column's
		// default, true.
		if err := tx.Model(&model.Workspace{}).Where("id = ?", w.ID).UpdateColumn("clear_context_default", false).Error; err != nil {
			return err
		}
	}
	return objectCreated(tx, addon.ObjectWorkspace, w.ID, w.UserID)
}

// createInBatches inserts rows, a batch at a time, then does each of after
// with each row; no rows are no INSERT.
func createInBatches[T any](tx *gorm.DB, rows iter.Seq[T], after ...func(T) error) error {
	if rows == nil {
		return nil
	}
	batch := make([]T, 0, accountImportBatch)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := tx.Create(&batch).Error; err != nil {
			return err
		}
		for _, f := range after {
			for _, row := range batch {
				if err := f(row); err != nil {
					return err
				}
			}
		}
		clear(batch)
		batch = batch[:0]
		return nil
	}
	for row := range rows {
		if batch = append(batch, row); len(batch) == accountImportBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// moveImportPlace has the account's last import know from, where workspaces of
// its file landed, as to: what it left out may still come in there.
func moveImportPlace(tx *gorm.DB, userID, from, to int64) error {
	var last model.AccountImport
	// Locked, or an import that ends meanwhile has its own overwritten.
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("user_id", "held").Where("user_id = ? AND held LIKE ?", userID, "%workspaces%").Limit(1).Find(&last).Error
	if err != nil || last.Held == "" {
		return err
	}
	// The server's own JSON: it reads, and writes.
	var held map[string]json.RawMessage
	var places map[string]int64
	_ = json.Unmarshal([]byte(last.Held), &held)
	_ = json.Unmarshal(held["workspaces"], &places)
	for theirs, here := range places {
		if here == from {
			places[theirs] = to
		}
	}
	held["workspaces"], _ = json.Marshal(places)
	out, _ := json.Marshal(held)
	return tx.Model(&last).Update("held", string(out)).Error
}
