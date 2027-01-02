// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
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
	&model.AccountImport{}, &model.AccountImportJob{}, &model.AccountImportFile{}, &model.MailingDelivery{},
	&model.GitHubInstallation{}, &model.GitLabConnection{}, &model.WorkspaceGitSync{},
	&model.SkillShare{}, &model.WorkspaceSkill{}, &model.Skill{}, &model.PanoDocTask{}, &model.PanoDoc{}, &model.TaskBlocker{},
	&model.SiteShare{}, &model.SiteShareEnd{}, &model.SiteBrowser{}, &model.EnrolmentCode{}, &model.Session{}, &model.ForkFolder{}, &model.Machine{},
	&model.WorkspaceIDReset{}, &model.HookDelivery{}, &model.HookRegistration{}, &model.Hook{}, &model.AgentNote{},
	&model.Telemetry{}, &model.HourlyTelemetry{}, &model.DailyTelemetry{}, &model.MonthlyTelemetry{},
	&model.AgentTokenNumber{}, &model.AccountLeaver{}, &model.AccountMove{}, &model.MergedWorkspace{}, &model.MovedSkill{},
}

// childRows are the tables whose rows name their account through another row,
// deleted before it, and counted with the rest.
var childRows = []struct {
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
}

// AccountCheck is asked inside the change that empties an account, before
// anything goes: an error keeps everything.
type AccountCheck = func(tx Tx) error

// Tx is a change under way, as an AccountCheck is given it: a controller runs
// no SQL, and only passes it on.
type Tx = *gorm.DB

// keptWhenEmptied are the userIDTables an emptied account keeps: what its
// person set, when they last exported, so emptying resets no limit, their
// agents' token number, so one that ended stays ended, who left it, and the
// service emails to them: the account stays, and is still to be told.
var keptWhenEmptied = []any{&model.AccountSetting{}, &model.AccountExport{}, &model.AgentTokenNumber{}, &model.AccountLeaver{}, &model.MailingDelivery{}}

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
		// Its agents are being stopped, and all it has is about to go.
		if err := heldForMove(tx, userID); err != nil {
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
		// Before anything says the person is gone: what they left waiting in
		// other people's accounts does not start.
		if err := pauseEverywhere(tx, userID, at); err != nil {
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
	if err := r.settleMoves(ctx, userID); err != nil {
		return model.DeletedAccount{}, err
	}
	return r.clearing(ctx, userID, func(tx *gorm.DB) (model.DeletedAccount, error) {
		// Held by its write, so two at once do not lock each other's rows.
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"cleared_at"})}).
			Create(&deleted).Error; err != nil {
			return model.DeletedAccount{}, err
		}
		out, err := deleteAccountRows(tx, userID, at, nil, hooks.accountDeleted)
		if err != nil {
			return out, err
		}
		// The email again: a build before this one kept the address in it.
		err = r.accounts().MarkCleared(tx, addon.Account{ID: userID, Email: model.DeletedEmail(userID), ClearedAt: &at})
		if errors.Is(err, ErrNotFound) {
			return out, nil // its store is not read now; AccountDeletion has it
		}
		return out, err
	})
}

// EmptyAccount deletes everything an account owns, as ClearDeletedAccount
// does, but keeps the account: its row, picture and keptWhenEmptied. stillDue
// is asked first, in the same transaction, and again if that is retried. Again,
// it deletes what was written since. It is ErrNotFound for an account that is
// not there or deleted, and touches nothing.
func (r *repository) EmptyAccount(ctx context.Context, userID int64, at time.Time, stillDue AccountCheck) (model.DeletedAccount, error) {
	if err := r.settleMoves(ctx, userID); err != nil {
		return model.DeletedAccount{}, err
	}
	return r.clearing(ctx, userID, func(tx *gorm.DB) (model.DeletedAccount, error) {
		// Held, so it is not deleted meanwhile.
		if err := r.accounts().Lock(tx, userID); err != nil {
			return model.DeletedAccount{}, err
		}
		if _, err := r.accounts().Get(tx, userID); err != nil {
			return model.DeletedAccount{}, err
		}
		if err := settled(tx, userID); err != nil {
			return model.DeletedAccount{}, err
		}
		if err := stillDue(tx); err != nil {
			return model.DeletedAccount{}, err
		}
		counts, err := countAccountRows(tx, userID, keptWhenEmptied)
		if err != nil {
			return model.DeletedAccount{}, err
		}
		out, err := deleteAccountRows(tx, userID, at, keptWhenEmptied, hooks.accountEmptied)
		out.Counts = counts
		return out, err
	})
}

// CountAccountData is what EmptyAccount would delete now, by table, with the
// files under "files"; it changes nothing. Rows add-ons keep are not counted.
func (r *repository) CountAccountData(ctx context.Context, userID int64) (map[string]int64, error) {
	var counts map[string]int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := r.accounts().Get(tx, userID); err != nil {
			return err
		}
		var err error
		counts, err = countAccountRows(tx, userID, keptWhenEmptied)
		return err
	}, reading(r.conn(ctx)))
	return counts, err
}

// reading is a transaction that sees one moment and writes nothing: on SQLite
// one that takes no write lock, so others go on writing beside it.
func reading(db *gorm.DB) *sql.TxOptions {
	opts := &sql.TxOptions{ReadOnly: true}
	if db.Dialector.Name() == "postgres" {
		opts.Isolation = sql.LevelRepeatableRead
	}
	return opts
}

// countAccountRows counts what deleteAccountRows deletes; a table with none is
// left out.
func countAccountRows(tx *gorm.DB, userID int64, keep []any) (map[string]int64, error) {
	counts := map[string]int64{}
	// count counts what rows picks, under its table's name.
	count := func(rows *gorm.DB) error {
		var n int64
		counted := rows.Count(&n)
		if n > 0 {
			counts[counted.Statement.Table] = n
		}
		return counted.Error
	}
	ids := func(m any) *gorm.DB { return tx.Model(m).Select("id").Where("user_id = ?", userID) }
	for _, m := range append([]any{&model.Workspace{}, &model.Task{}}, userIDTables...) {
		if keeps(keep, m) {
			continue
		}
		if err := count(tx.Model(m).Where("user_id = ?", userID)); err != nil {
			return nil, err
		}
	}
	for _, child := range childRows {
		if err := count(tx.Model(child.m).Where("? IN (?)", child.column, ids(child.of))); err != nil {
			return nil, err
		}
	}
	if err := count(tx.Model(&model.SlackWorkspaceLink{}).Where("workspace_id IN (?)", ids(&model.Workspace{}))); err != nil {
		return nil, err
	}
	var workspaces []model.Workspace
	if err := tx.Select("id", "fork_of_id").Where("user_id = ?", userID).Find(&workspaces).Error; err != nil {
		return nil, err
	}
	_, files, err := accountFiles(tx, userID, workspaces)
	if files > 0 {
		counts["files"] = files
	}
	return counts, err
}

// keeps reports whether m's table is one of keep.
func keeps(keep []any, m any) bool {
	return slices.ContainsFunc(keep, func(k any) bool { return reflect.TypeOf(k) == reflect.TypeOf(m) })
}

// clearing runs clear, which deletes rows of an account, in one transaction
// that sees one moment, and again while a write under way refuses it.
func (r *repository) clearing(ctx context.Context, userID int64, clearRows func(*gorm.DB) (model.DeletedAccount, error)) (model.DeletedAccount, error) {
	for attempt := 1; ; attempt++ {
		var out model.DeletedAccount
		err := r.change(ctx, func(tx *gorm.DB) error {
			// A clash is no error while another attempt follows. Marked here, so
			// that what runs after the commit, and is not tried again, is not.
			if attempt < clearAttempts {
				tx = tx.WithContext(dbconn.Retried(tx.Statement.Context, clashed))
			}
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
			var err error
			out, err = clearRows(tx)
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
	return errors.Is(err, gorm.ErrForeignKeyViolated) || clashed(err)
}

// clashed reports whether Postgres refused err's statement for the sake of
// another transaction: a serialization failure or a deadlock.
func clashed(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "40001" || pg.Code == "40P01")
}

// deleteAccountRows deletes every row of the account but its own in users and
// those of the tables in keep, inside tx, and then runs done, the add-ons'
// hooks for the rows they keep.
func deleteAccountRows(tx *gorm.DB, userID int64, at time.Time, keep []any, done []func(*gorm.DB, int64, time.Time) error) (model.DeletedAccount, error) {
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
		tx.Where("workspace_id IN (?)", ids(&model.Workspace{})).Find(&out.SlackLinks),
		tx.Select("id", "user_id", "by_user_id", "kind", "thing_id", "file_sum").Where("user_id = ? AND status IN ?", userID, []int16{model.AccountImportQueued, model.AccountImportRunning}).
			Order("id").Find(&out.Imports),
	} {
		if read.Error != nil {
			return out, read.Error
		}
	}
	if len(gitlab) > 0 {
		out.GitLab = &gitlab[0]
	}
	files, _, err := accountFiles(tx, userID, workspaces)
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
		out.WorkspaceIDs = append(out.WorkspaceIDs, w.ID)
		// Its files were queued already, with the account's.
		if _, err := deleteWorkspaceRows(tx, w.ID, userID); err != nil {
			return out, err
		}
	}

	// 3. The rows that name their account through another: before that one,
	//    and for a task left without its workspace, before the task, whose
	//    foreign keys would refuse the delete.
	for _, child := range childRows {
		if err := tx.Where("? IN (?)", child.column, ids(child.of)).Delete(child.m).Error; err != nil {
			return out, err
		}
	}
	if err := tx.Where("user_id = ?", userID).Delete(&model.Task{}).Error; err != nil {
		return out, err
	}

	// 4. Everything else, by its account.
	for _, m := range userIDTables {
		if keeps(keep, m) {
			continue
		}
		if err := tx.Where("user_id = ?", userID).Delete(m).Error; err != nil {
			return out, err
		}
	}
	// AccountDeletion says the person is gone, wherever they worked. A row that
	// names nobody stays, so those accounts still know that somebody left.
	if !keeps(keep, &model.AccountLeaver{}) {
		var left []model.AccountLeaver
		if err := tx.Where("member_user_id = ? AND user_id <> ?", userID, userID).Find(&left).Error; err != nil {
			return out, err
		}
		if len(left) > 0 {
			for i := range left {
				left[i].MemberUserID = 0
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&left).Error; err != nil {
				return out, err
			}
		}
		if err := tx.Where("member_user_id = ?", userID).Delete(&model.AccountLeaver{}).Error; err != nil {
			return out, err
		}
	}
	for _, id := range docIDs {
		if err := runHooks(hooks.panoDocDeleted, func(f func(*gorm.DB, int64) error) error { return f(tx, id) }); err != nil {
			return out, err
		}
	}
	return out, runHooks(done, func(f func(*gorm.DB, int64, time.Time) error) error { return f(tx, userID, at) })
}

// accountFiles are the keys of the files the account's rows name, by store,
// and how many files that is: an attachment may have been kept under several.
func accountFiles(tx *gorm.DB, userID int64, workspaces []model.Workspace) (map[string][]string, int64, error) {
	mine := func(m any) *gorm.DB { return tx.Model(m).Select("id").Where("user_id = ?", userID) }
	keys := map[string][]string{}
	var skills, pano, hooked, imports []string
	for _, read := range []*gorm.DB{
		tx.Model(&model.SkillFile{}).Where("skill_id IN (?)", mine(&model.Skill{})).Pluck("storage_id", &skills),
		tx.Model(&model.PanoFile{}).Where("doc_id IN (?)", mine(&model.PanoDoc{})).Pluck("storage_id", &pano),
		tx.Model(&model.Hook{}).Where("user_id = ?", userID).Pluck("blob_key", &hooked),
		tx.Model(&model.AccountImportJob{}).Where("user_id = ? AND file_key <> ''", userID).Pluck("file_key", &imports),
	} {
		if read.Error != nil {
			return nil, 0, read.Error
		}
	}
	keys[model.FileStoreSkills], keys[model.FileStorePano], keys[model.FileStoreHooks] = skills, pano, hooked
	keys[model.FileStoreImports] = imports

	// The tasks', by account and not by workspace: one written behind the
	// deletion has no workspace left. A fork's files are its parent's.
	attached := map[string]bool{}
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
		return nil, 0, err
	}
	var merged []int64
	if err := tx.Model(&model.MergedWorkspace{}).Where("user_id = ?", userID).Pluck("other_id", &merged).Error; err != nil {
		return nil, 0, err
	}
	former = append(former, merged...)
	if err := tx.Model(&model.Task{}).Select("id AS task_id, parent_id, workspace_id, attachments").
		Where("user_id = ?", userID).Scan(&ofTasks).Error; err != nil {
		return nil, 0, err
	}
	if err := tx.Model(&model.Message{}).Select("messages.task_id, tasks.parent_id, tasks.workspace_id, messages.attachments").
		Joins("JOIN tasks ON tasks.id = messages.task_id").Where("tasks.user_id = ?", userID).Scan(&ofMessages).Error; err != nil {
		return nil, 0, err
	}
	shared, err := filesOthersName(tx, userID)
	if err != nil {
		return nil, 0, err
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
			if shared[a.ID] {
				continue
			}
			attached[a.ID] = true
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
		return nil, 0, err
	}
	keys[model.FileStoreAttachments] = append(keys[model.FileStoreAttachments], flat...)
	for _, id := range flat {
		attached[id] = true
	}
	return keys, int64(len(attached) + len(skills) + len(pano) + len(hooked)), nil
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

// ListDeletedFiles lists the files to remove from store, up to limit, past the
// key after in the order they are listed.
func (r *repository) ListDeletedFiles(ctx context.Context, store, after string, limit int) ([]model.DeletedFile, error) {
	var files []model.DeletedFile
	err := r.conn(ctx).Where("store = ? AND storage_key > ? AND created_at <= ?", store, after, time.Now().UTC()).Order("storage_key").Limit(limit).Find(&files).Error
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
