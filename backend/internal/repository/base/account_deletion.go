// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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
	&model.SiteShare{}, &model.EnrolmentCode{}, &model.Session{}, &model.ForkFolder{}, &model.Machine{},
	&model.WorkspaceIDReset{}, &model.HookDelivery{}, &model.HookRegistration{}, &model.Hook{}, &model.AgentNote{},
	&model.Telemetry{}, &model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
}

// liveSessions are the statuses of a session whose process may still run.
var liveSessions = []string{"starting", "running", "away"}

// deleteAttempts is how many times an account's deletion is tried when an
// agent at work writes a row behind it.
const deleteAttempts = 3

// DeleteAccount deletes everything an account owns and marks its own row
// deleted at at, all in one transaction: the row stays, with the email under
// DeletedEmail and neither name nor picture, for the audit log. It is
// ErrNotFound for an account that is not there or already deleted, and
// answers what is left to undo outside the database; its files are kept as
// DeletedFile rows.
func (r *repository) DeleteAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error) {
	for attempt := 1; ; attempt++ {
		gone, err := r.clearAccount(ctx, userID, at, func(tx *gorm.DB) (model.User, error) {
			var u model.User
			// Held, so of two deletions at once one finds the account gone.
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).Take(&u).Error
			return u, err
		}, func(tx *gorm.DB, u model.User) error {
			return tx.Model(&model.User{}).Where("id = ?", userID).UpdateColumns(map[string]any{
				"email": model.DeletedEmail(u.ID, u.Email), "name": "", "picture": "", "updated_at": at, "deleted_at": at,
			}).Error
		})
		// Its agents work on until it commits: a task made and written to
		// meanwhile is refused the delete by its own messages.
		if errors.Is(err, gorm.ErrForeignKeyViolated) && attempt < deleteAttempts {
			continue
		}
		return gone, err
	}
}

// ClearDeletedAccount deletes what was written for an account after it was
// deleted, by a request then under way or an instance that had not heard. It
// is ErrNotFound for an account that is not deleted, and touches nothing.
func (r *repository) ClearDeletedAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error) {
	return r.clearAccount(ctx, userID, at, func(tx *gorm.DB) (model.User, error) {
		var u model.User
		err := tx.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", userID).Take(&u).Error
		return u, err
	}, func(*gorm.DB, model.User) error { return nil })
}

// clearAccount deletes the rows of the account take finds, then runs then,
// in one transaction.
func (r *repository) clearAccount(ctx context.Context, userID int64, at time.Time,
	take func(tx *gorm.DB) (model.User, error), then func(tx *gorm.DB, u model.User) error) (model.DeletedAccount, error) {
	var out model.DeletedAccount
	err := r.change(ctx, func(tx *gorm.DB) error {
		u, err := take(tx)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if out, err = deleteAccountRows(tx, u, at); err != nil {
			return err
		}
		return then(tx, u)
	})
	if err != nil {
		return model.DeletedAccount{}, err
	}
	return out, nil
}

// deleteAccountRows deletes every row of the account but its own in users,
// inside tx.
func deleteAccountRows(tx *gorm.DB, u model.User, at time.Time) (model.DeletedAccount, error) {
	userID := u.ID
	var out model.DeletedAccount
	mine := func(m any) *gorm.DB { return tx.Model(m).Where("user_id = ?", userID) }
	ids := func(m any) *gorm.DB { return mine(m).Select("id") }

	// 1. What names files, processes, connections and a token, read before
	//    it goes. The tasks are held: an agent's write to one waits, then
	//    fails, instead of landing between its messages' delete and its own.
	var workspaces []model.Workspace
	// Forks first: each is deleted before the parent it is a fork of.
	if err := tx.Select("id", "fork_of_id").Where("user_id = ?", userID).Order("fork_of_id DESC, id").Find(&workspaces).Error; err != nil {
		return out, err
	}
	out.Workspaces = len(workspaces)
	var held, docIDs []int64
	var gitlab []model.GitLabConnection
	for _, read := range []*gorm.DB{
		mine(&model.Task{}).Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Pluck("id", &held),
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
	if err := keepFiles(tx, u, workspaces, at); err != nil {
		return out, err
	}

	// 2. The workspaces, each with its tasks and its add-ons' hooks. A Slack
	//    channel's row has no account of its own and holds a token.
	if err := tx.Where("workspace_id IN (?)", ids(&model.Workspace{})).Delete(&model.SlackWorkspaceLink{}).Error; err != nil {
		return out, err
	}
	for _, w := range workspaces {
		if err := deleteWorkspaceRows(tx, w.ID, userID); err != nil {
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

// keepFiles writes a DeletedFile for each file the account's rows name, for
// the server to remove once the deletion commits.
func keepFiles(tx *gorm.DB, u model.User, workspaces []model.Workspace, at time.Time) error {
	mine := func(m any) *gorm.DB { return tx.Model(m).Select("id").Where("user_id = ?", u.ID) }
	keys := map[string][]string{}
	var skills, pano, hooked []string
	for _, read := range []*gorm.DB{
		tx.Model(&model.SkillFile{}).Where("skill_id IN (?)", mine(&model.Skill{})).Pluck("storage_id", &skills),
		tx.Model(&model.PanoFile{}).Where("doc_id IN (?)", mine(&model.PanoDoc{})).Pluck("storage_id", &pano),
		tx.Model(&model.Hook{}).Where("user_id = ?", u.ID).Pluck("blob_key", &hooked),
	} {
		if read.Error != nil {
			return read.Error
		}
	}
	keys[model.FileStoreSkills], keys[model.FileStorePano], keys[model.FileStoreHooks] = skills, pano, hooked
	keys[model.FileStoreAvatars] = []string{storage.AvatarKey(u.ID, u.Picture)}

	// The tasks', by account and not by workspace: one written behind the
	// deletion has no workspace left. A fork's files are its parent's.
	content := map[int64]int64{}
	for _, w := range workspaces {
		content[w.ID] = w.ContentID()
	}
	type row struct {
		TaskID, WorkspaceID int64
		Attachments         string
	}
	var ofTasks, ofMessages []row
	if err := tx.Model(&model.Task{}).Select("id AS task_id, workspace_id, attachments").
		Where("user_id = ?", u.ID).Scan(&ofTasks).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.Message{}).Select("messages.task_id, tasks.workspace_id, messages.attachments").
		Joins("JOIN tasks ON tasks.id = messages.task_id").Where("tasks.user_id = ?", u.ID).Scan(&ofMessages).Error; err != nil {
		return err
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
			keys[model.FileStoreAttachments] = append(keys[model.FileStoreAttachments], storage.AttachmentKeys(ws, rw.TaskID, a.ID, a.URL)...)
		}
	}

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

// ListDeletedFiles lists the files deleted accounts left, up to limit, past
// after in the order they are listed.
func (r *repository) ListDeletedFiles(ctx context.Context, after model.DeletedFile, limit int) ([]model.DeletedFile, error) {
	var files []model.DeletedFile
	err := r.conn(ctx).Where("store > ? OR (store = ? AND storage_key > ?)", after.Store, after.Store, after.StorageKey).
		Order("store, storage_key").Limit(limit).Find(&files).Error
	return files, err
}

// ForgetDeletedFile drops the row of a file that is removed.
func (r *repository) ForgetDeletedFile(ctx context.Context, f model.DeletedFile) error {
	return r.conn(ctx).Where("store = ? AND storage_key = ?", f.Store, f.StorageKey).Delete(&model.DeletedFile{}).Error
}

// ListAccountsDeletedSince lists the accounts deleted at since or later.
func (r *repository) ListAccountsDeletedSince(ctx context.Context, since time.Time) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Unscoped().Model(&model.User{}).Where("deleted_at IS NOT NULL AND deleted_at >= ?", since).
		Order("id").Pluck("id", &ids).Error
	return ids, err
}

// ListAccountsDeletedBefore lists the accounts deleted at before or earlier:
// those whose row may be purged. One never deleted has no time and is never
// among them.
func (r *repository) ListAccountsDeletedBefore(ctx context.Context, before time.Time) ([]int64, error) {
	ids := []int64{}
	err := r.conn(ctx).Unscoped().Model(&model.User{}).Where("deleted_at IS NOT NULL AND deleted_at <= ?", before).
		Order("id").Pluck("id", &ids).Error
	return ids, err
}

// PurgeDeletedAccount removes the row a deleted account left, and reports
// whether it did: of several instances purging at once, one does. The DELETE
// checks deleted_at itself, so an account that is not deleted, or was after
// before, is never removed whatever id it is asked for.
func (r *repository) PurgeDeletedAccount(ctx context.Context, userID int64, before time.Time) (bool, error) {
	res := r.conn(ctx).Unscoped().Where("id = ? AND deleted_at IS NOT NULL AND deleted_at <= ?", userID, before).
		Delete(&model.User{})
	return res.RowsAffected > 0, res.Error
}
