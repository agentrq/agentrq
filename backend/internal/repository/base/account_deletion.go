// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/model"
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

// DeleteAccount deletes everything an account owns and marks its own row
// deleted at at, all in one transaction: the row stays, with the email under
// DeletedEmail and neither name nor picture, for the audit log. It is
// ErrNotFound for an account that is not there or already deleted, and
// answers what is left to undo outside the database.
func (r *repository) DeleteAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error) {
	var out model.DeletedAccount
	err := r.change(ctx, func(tx *gorm.DB) error {
		var u model.User
		// Held, so of two deletions at once one finds the account gone.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", userID).Take(&u).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if out, err = deleteAccountRows(tx, userID, at); err != nil {
			return err
		}
		out.Picture = u.Picture
		return tx.Model(&model.User{}).Where("id = ?", userID).UpdateColumns(map[string]any{
			"email": model.DeletedEmail(u.ID, u.Email), "name": "", "picture": "", "updated_at": at, "deleted_at": at,
		}).Error
	})
	if err != nil {
		return model.DeletedAccount{}, err
	}
	return out, nil
}

// ClearDeletedAccount deletes what was written for an account after it was
// deleted, by a request then under way or an instance that had not heard. It
// is ErrNotFound for an account that is not deleted, and touches nothing.
func (r *repository) ClearDeletedAccount(ctx context.Context, userID int64, at time.Time) (model.DeletedAccount, error) {
	var out model.DeletedAccount
	err := r.change(ctx, func(tx *gorm.DB) error {
		var u model.User
		err := tx.Unscoped().Where("id = ? AND deleted_at IS NOT NULL", userID).Take(&u).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out, err = deleteAccountRows(tx, userID, at)
		return err
	})
	if err != nil {
		return model.DeletedAccount{}, err
	}
	return out, nil
}

// deleteAccountRows deletes every row of the account but its own in users,
// inside tx.
func deleteAccountRows(tx *gorm.DB, userID int64, at time.Time) (model.DeletedAccount, error) {
	out := model.DeletedAccount{Attachments: map[int64][]model.TaskAttachment{}}

	// 1. What names files, connections and a token, read before it goes.
	var workspaces []model.Workspace
	// Forks first: each is deleted before the parent it is a fork of.
	if err := tx.Select("id", "fork_of_id").Where("user_id = ?", userID).Order("fork_of_id DESC, id").Find(&workspaces).Error; err != nil {
		return out, err
	}
	for _, w := range workspaces {
		out.WorkspaceIDs = append(out.WorkspaceIDs, w.ID)
		atts, err := workspaceAttachments(tx, w.ID)
		if err != nil {
			return out, err
		}
		if len(atts) > 0 {
			out.Attachments[w.ContentID()] = append(out.Attachments[w.ContentID()], atts...)
		}
	}
	mine := func(m any) *gorm.DB { return tx.Model(m).Where("user_id = ?", userID) }
	ids := func(m any) *gorm.DB { return mine(m).Select("id") }
	var docIDs []int64
	for _, read := range []*gorm.DB{
		mine(&model.Machine{}).Pluck("id", &out.MachineIDs),
		mine(&model.PanoDoc{}).Pluck("id", &docIDs),
		mine(&model.Hook{}).Pluck("blob_key", &out.HookModules),
		tx.Model(&model.SkillFile{}).Where("skill_id IN (?)", ids(&model.Skill{})).Pluck("storage_id", &out.SkillFiles),
		tx.Model(&model.PanoFile{}).Where("doc_id IN (?)", ids(&model.PanoDoc{})).Pluck("storage_id", &out.PanoFiles),
	} {
		if read.Error != nil {
			return out, read.Error
		}
	}
	var gitlab []model.GitLabConnection
	if err := tx.Where("user_id = ?", userID).Limit(1).Find(&gitlab).Error; err != nil {
		return out, err
	}
	if len(gitlab) > 0 {
		out.GitLab = &gitlab[0]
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
