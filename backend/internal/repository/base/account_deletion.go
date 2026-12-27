// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// userIDTables are the tables whose user_id names the account a row belongs
// to, all deleted with it. Tasks and workspaces go before, with what hangs on
// them. A test fails on a model left out.
var userIDTables = []any{
	&model.Message{}, &model.TaskStateTransition{}, &model.TaskLatency{},
	&model.HourlyTaskLatency{}, &model.DailyTaskLatency{}, &model.MonthlyTaskLatency{},
	&model.Event{}, &model.EventTrigger{}, &model.Workflow{}, &model.WorkflowStep{},
	&model.PushSubscription{}, &model.Memory{}, &model.Preset{}, &model.AccountSetting{}, &model.AccountExport{},
	&model.GitHubInstallation{}, &model.GitLabConnection{}, &model.WorkspaceGitSync{},
	&model.SkillShare{}, &model.WorkspaceSkill{}, &model.Skill{}, &model.PanoDocTask{}, &model.PanoDoc{},
	&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}, &model.EnrolmentCode{}, &model.Session{}, &model.ForkFolder{}, &model.Machine{},
	&model.WorkspaceIDReset{}, &model.HookDelivery{}, &model.HookRegistration{}, &model.Hook{}, &model.AgentNote{},
	&model.Telemetry{}, &model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
}

// liveSessions are the statuses of a session whose process may still run.
var liveSessions = []string{"starting", "running", "away"}

// clearAttempts is how many times an account's rows are deleted when a write
// under way refuses it.
const clearAttempts = 10

// DeleteAccount marks the account deleted at at: its row stays, with
// DeletedEmail for its email and neither name nor picture. It
// touches nothing else but what add-ons keep under the address, so its owner
// does not wait: ClearDeletedAccount
// deletes the rest. It is ErrNotFound for an account that is not there or
// already deleted.
func (r *repository) DeleteAccount(ctx context.Context, userID int64, at time.Time) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := accounts.Share(tx); err != nil {
			return err
		}
		// Held, so of two deletions at once one finds the account gone.
		if err := r.accounts().Lock(tx, userID); err != nil {
			return err
		}
		u, err := r.accounts().Get(tx, userID)
		if err != nil {
			return err
		}
		// The row is the only one that names the picture.
		if err := keepFiles(tx, at, map[string][]string{model.FileStoreAvatars: {storage.AvatarKey(u.ID, u.Picture)}}); err != nil {
			return err
		}
		// The last anyone knows of the address.
		if err := runHooks(hooks.accountDeleting, func(f func(*gorm.DB, int64, string, time.Time) error) error { return f(tx, u.ID, u.Email, at) }); err != nil {
			return err
		}
		// Beside the store's row, which a server that runs without the add-on
		// keeping it cannot read: the account's tokens must stay refused.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AccountDeletion{UserID: userID, DeletedAt: at}).Error; err != nil {
			return err
		}
		return r.accounts().MarkDeleted(tx, addon.Account{ID: userID, Email: model.DeletedEmail(userID), UpdatedAt: at, DeletedAt: &at})
	})
}

func (r *repository) AccountDeleted(ctx context.Context, userID int64) (bool, error) {
	_, err := r.deletion(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// ClearDeletedAccount deletes everything a deleted account owns but its row,
// in one transaction, and answers what is left to undo outside the database;
// its files are kept as DeletedFile rows. Again, it deletes what a request
// then under way, or an instance that had not heard, wrote since. It is
// ErrNotFound for an account that is not deleted, and touches nothing.
func (r *repository) ClearDeletedAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error) {
	// Asked before the transaction, whose first statement holds the tasks: a
	// deleted account never comes back, so the answer stays true.
	deleted, err := r.deletion(ctx, userID)
	if err != nil {
		return model.DeletedAccount{}, err
	}
	deleted.ClearedAt = &at
	for attempt := 1; ; attempt++ {
		var out model.DeletedAccount
		err := r.change(ctx, func(tx *gorm.DB) error {
			// The tasks are held, and first, as this is when the snapshot is
			// taken: an agent's message to one either is in it or waits, then
			// fails, instead of refusing the task its delete.
			var held []int64
			if err := tx.Model(&model.Task{}).Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", userID).
				Order("id").Pluck("id", &held).Error; err != nil {
				return err
			}
			if err := accounts.Share(tx); err != nil {
				return err
			}
			// Held by its write, so two at once do not lock each other's rows.
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"cleared_at"})}).
				Create(&deleted).Error; err != nil {
				return err
			}
			var err error
			if out, err = deleteAccountRows(tx, userID, at); err != nil {
				return err
			}
			// The email again: a build before this one kept the address in it.
			err = r.accounts().MarkCleared(tx, addon.Account{ID: userID, Email: model.DeletedEmail(userID), ClearedAt: &at})
			if errors.Is(err, ErrNotFound) {
				return nil // its store is not read now; AccountDeletion has it
			}
			return err
		}, snapshot(r.conn(ctx))...)
		if err == nil {
			return out, nil
		}
		if !writtenMeanwhile(err) || attempt == clearAttempts {
			return model.DeletedAccount{}, err
		}
	}
}

// deletion is the record of a deleted account, from its row or, when its store
// is not read now, from AccountDeletion; ErrNotFound for one not deleted.
func (r *repository) deletion(ctx context.Context, userID int64) (model.AccountDeletion, error) {
	a, err := r.accounts().Deleted(r.conn(ctx), userID)
	if err == nil {
		return model.AccountDeletion{UserID: userID, DeletedAt: *a.DeletedAt}, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return model.AccountDeletion{}, err
	}
	// An account that is there is never cleared, whatever is on record.
	if _, err := r.accounts().Get(r.conn(ctx), userID); err == nil {
		return model.AccountDeletion{}, ErrNotFound
	} else if !errors.Is(err, ErrNotFound) {
		return model.AccountDeletion{}, err
	}
	var d model.AccountDeletion
	err = r.conn(ctx).Where("user_id = ?", userID).Take(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return d, ErrNotFound
	}
	return d, err
}

// snapshot makes a Postgres transaction see one moment: a row written after
// it began stays, for the next clear, instead of being deleted with its file
// never listed. SQLite's always does.
func snapshot(db *gorm.DB) []*sql.TxOptions {
	if db.Dialector.Name() == "postgres" {
		return []*sql.TxOptions{{Isolation: sql.LevelRepeatableRead}}
	}
	return nil
}

// writtenMeanwhile reports whether err is another write's doing, which a new
// transaction gets past: a message added to a task being deleted, or a row
// changed since the snapshot.
func writtenMeanwhile(err error) bool {
	var pg *pgconn.PgError
	return errors.Is(err, gorm.ErrForeignKeyViolated) ||
		errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01") // serialization failure, deadlock
}

// deleteAccountRows deletes every row of the account but its own in users,
// inside tx.
func deleteAccountRows(tx *gorm.DB, userID int64, at time.Time) (model.DeletedAccount, error) {
	var out model.DeletedAccount
	mine := func(m any) *gorm.DB { return tx.Model(m).Where("user_id = ?", userID) }
	ids := func(m any) *gorm.DB { return mine(m).Select("id") }

	// 1. What names files, processes, connections and a token, read before
	//    it goes.
	var workspaces []model.Workspace
	// Forks first: each is deleted before the parent it is a fork of.
	if err := tx.Select("id", "fork_of_id").Where("user_id = ?", userID).Order("fork_of_id DESC, id").Find(&workspaces).Error; err != nil {
		return out, err
	}
	var docIDs []int64
	var gitlab []model.GitLabConnection
	for _, read := range []*gorm.DB{
		mine(&model.PanoDoc{}).Pluck("id", &docIDs),
		mine(&model.Machine{}).Pluck("id", &out.MachineIDs),
		mine(&model.Session{}).Select("machine_id", "id").Where("status IN ?", liveSessions).Scan(&out.Sessions),
		tx.Where("user_id = ?", userID).Limit(1).Find(&gitlab),
	} {
		if read.Error != nil {
			return out, read.Error
		}
	}
	if len(gitlab) > 0 {
		out.GitLab = &gitlab[0]
	}
	files, err := accountFiles(tx, userID, workspaces)
	if err != nil {
		return out, err
	}
	if err := keepFiles(tx, at, files); err != nil {
		return out, err
	}
	// The account's flat files are queued, and from here nobody's: the record
	// stays, so no other account's row can claim one not yet removed.
	if err := tx.Model(&model.FlatAttachment{}).Where("user_id = ?", userID).Update("user_id", 0).Error; err != nil {
		return out, err
	}

	// 2. The workspaces, each with its tasks and its add-ons' hooks. A Slack
	//    channel's row has no account of its own and holds a token.
	if err := tx.Where("workspace_id IN (?)", ids(&model.Workspace{})).Delete(&model.SlackWorkspaceLink{}).Error; err != nil {
		return out, err
	}
	for _, w := range workspaces {
		// Its files were queued already, with the account's.
		if _, err := deleteWorkspaceRows(tx, w.ID, userID); err != nil {
			return out, err
		}
	}

	// 3. The rows that name their account through another: before that one,
	//    and for a task left without its workspace, before the task, whose
	//    foreign keys would refuse the delete.
	for _, child := range []struct {
		m      any
		column clause.Column
		of     any
	}{
		{&model.Message{}, clause.Column{Name: "task_id"}, &model.Task{}},
		{&model.ToolCall{}, clause.Column{Name: "task_id"}, &model.Task{}},
		{&model.TaskPlan{}, clause.Column{Name: "id"}, &model.Task{}},
		{&model.TaskAgentSession{}, clause.Column{Name: "id"}, &model.Task{}},
		{&model.SlackTaskThread{}, clause.Column{Name: "task_id"}, &model.Task{}},
		{&model.SkillFile{}, clause.Column{Name: "skill_id"}, &model.Skill{}},
		{&model.PanoFile{}, clause.Column{Name: "doc_id"}, &model.PanoDoc{}},
		{&model.PanoComment{}, clause.Column{Name: "doc_id"}, &model.PanoDoc{}},
		{&model.PanoDocTask{}, clause.Column{Name: "doc_id"}, &model.PanoDoc{}},
		{&model.HookDeliveryKey{}, clause.Column{Name: "registration_id"}, &model.HookRegistration{}},
	} {
		if err := tx.Where("? IN (?)", child.column, ids(child.of)).Delete(child.m).Error; err != nil {
			return out, err
		}
	}
	if err := tx.Where("user_id = ?", userID).Delete(&model.Task{}).Error; err != nil {
		return out, err
	}

	// 4. Everything else, by its account.
	for _, m := range userIDTables {
		if err := tx.Where("user_id = ?", userID).Delete(m).Error; err != nil {
			return out, err
		}
	}
	for _, id := range docIDs {
		if err := runHooks(hooks.panoDocDeleted, func(f func(*gorm.DB, int64) error) error { return f(tx, id) }); err != nil {
			return out, err
		}
	}
	return out, runHooks(hooks.accountDeleted, func(f func(*gorm.DB, int64, time.Time) error) error { return f(tx, userID, at) })
}

// accountFiles are the keys of the files the account's rows name, by store.
func accountFiles(tx *gorm.DB, userID int64, workspaces []model.Workspace) (map[string][]string, error) {
	mine := func(m any) *gorm.DB { return tx.Model(m).Select("id").Where("user_id = ?", userID) }
	keys := map[string][]string{}
	var skills, pano, hooked []string
	for _, read := range []*gorm.DB{
		tx.Model(&model.SkillFile{}).Where("skill_id IN (?)", mine(&model.Skill{})).Pluck("storage_id", &skills),
		tx.Model(&model.PanoFile{}).Where("doc_id IN (?)", mine(&model.PanoDoc{})).Pluck("storage_id", &pano),
		tx.Model(&model.Hook{}).Where("user_id = ?", userID).Pluck("blob_key", &hooked),
	} {
		if read.Error != nil {
			return nil, read.Error
		}
	}
	keys[model.FileStoreSkills], keys[model.FileStorePano], keys[model.FileStoreHooks] = skills, pano, hooked

	// The tasks', by account and not by workspace: one written behind the
	// deletion has no workspace left. A fork's files are its parent's.
	content := map[int64]int64{}
	for _, w := range workspaces {
		content[w.ID] = w.ContentID()
	}
	type row struct {
		TaskID, ParentID, WorkspaceID int64
		Attachments                   string
	}
	var ofTasks, ofMessages []row
	// An id reset told to skip a file left it under the id the workspace had.
	// Its task may have moved since, so each is queued under every former id.
	var former []int64
	if err := tx.Model(&model.WorkspaceIDReset{}).Where("user_id = ?", userID).Pluck("old_id", &former).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&model.Task{}).Select("id AS task_id, parent_id, workspace_id, attachments").
		Where("user_id = ?", userID).Scan(&ofTasks).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&model.Message{}).Select("messages.task_id, tasks.parent_id, tasks.workspace_id, messages.attachments").
		Joins("JOIN tasks ON tasks.id = messages.task_id").Where("tasks.user_id = ?", userID).Scan(&ofMessages).Error; err != nil {
		return nil, err
	}
	for _, rw := range append(ofTasks, ofMessages...) {
		var atts []storedAttachment
		if json.Unmarshal([]byte(rw.Attachments), &atts) != nil {
			continue // none, or not a list
		}
		ws := rw.WorkspaceID
		if c, ok := content[ws]; ok {
			ws = c
		}
		for _, a := range atts {
			// A run names its schedule's files, which may be all that is
			// left naming them.
			ref := storage.AttachmentRef{TaskID: rw.TaskID, ParentID: rw.ParentID, ID: a.ID, Link: a.URL}
			keys[model.FileStoreAttachments] = append(keys[model.FileStoreAttachments], ref.Keys(ws)...)
			for _, old := range former {
				for _, owner := range ref.Owners() {
					keys[model.FileStoreAttachments] = append(keys[model.FileStoreAttachments], storage.AttachmentKey(old, owner, a.ID))
				}
			}
		}
	}
	// Those kept flat, by their record: a row may name another account's.
	var flat []string
	if err := tx.Model(&model.FlatAttachment{}).Where("user_id = ?", userID).Pluck("id", &flat).Error; err != nil {
		return nil, err
	}
	keys[model.FileStoreAttachments] = append(keys[model.FileStoreAttachments], flat...)
	return keys, nil
}

// keepFiles writes a DeletedFile for each of keys, by store, for the server
// to remove once the transaction commits.
func keepFiles(tx *gorm.DB, at time.Time, keys map[string][]string) error {
	var files []model.DeletedFile
	for store, ks := range keys {
		for _, k := range ks {
			if storage.Storable(k) {
				files = append(files, model.DeletedFile{Store: store, StorageKey: k, CreatedAt: at})
			}
		}
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(files, 200).Error
}

// ListDeletedFiles lists the files deleted accounts left in store, up to
// limit, past the key after in the order they are listed.
func (r *repository) ListDeletedFiles(ctx context.Context, store, after string, limit int) ([]model.DeletedFile, error) {
	var files []model.DeletedFile
	err := r.conn(ctx).Where("store = ? AND storage_key > ?", store, after).Order("storage_key").Limit(limit).Find(&files).Error
	return files, err
}

// ForgetDeletedFile drops the row of a file that is removed.
func (r *repository) ForgetDeletedFile(ctx context.Context, f model.DeletedFile) error {
	return r.conn(ctx).Where("store = ? AND storage_key = ?", f.Store, f.StorageKey).Delete(&model.DeletedFile{}).Error
}

// ListAccountsDeletedSince lists the accounts deleted at since or later: those
// the store has, an instance of an older version having written no
// AccountDeletion, and those it cannot read now. With the store's error come
// those the server recorded itself.
func (r *repository) ListAccountsDeletedSince(ctx context.Context, since time.Time) ([]int64, error) {
	ids := []int64{}
	if err := r.conn(ctx).Model(&model.AccountDeletion{}).Where("deleted_at >= ?", since).Pluck("user_id", &ids).Error; err != nil {
		return nil, err
	}
	kept, err := r.accounts().DeletedSince(r.conn(ctx), since)
	for _, a := range kept {
		ids = append(ids, a.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids), err
}

// ListAccountsToClear lists the deleted accounts whose data is still there, or
// whose row still names an address, those deleted at since or later, and those
// last cleared at clearedBefore or earlier.
func (r *repository) ListAccountsToClear(ctx context.Context, since, clearedBefore time.Time) ([]int64, error) {
	deleted, err := r.accounts().DeletedSince(r.conn(ctx), time.Time{})
	if err != nil {
		return nil, err
	}
	// Those whose store is not read now: their data is still the server's to
	// delete.
	var recorded []model.AccountDeletion
	if err := r.conn(ctx).Find(&recorded).Error; err != nil {
		return nil, err
	}
	due := func(deletedAt time.Time, clearedAt *time.Time) bool {
		return clearedAt == nil || !deletedAt.Before(since) || !clearedAt.After(clearedBefore)
	}
	ids, read := []int64{}, make(map[int64]bool, len(deleted))
	for _, a := range deleted {
		read[a.ID] = true
		if due(*a.DeletedAt, a.ClearedAt) || !strings.HasSuffix(a.Email, model.DeletedEmailSuffix) {
			ids = append(ids, a.ID)
		}
	}
	for _, d := range recorded {
		if !read[d.UserID] && due(d.DeletedAt, d.ClearedAt) {
			ids = append(ids, d.UserID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}
