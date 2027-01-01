// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"cmp"
	"context"
	"reflect"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Event triggers and workflow steps start tasks by themselves, so those of
// somebody who left an account wait as their schedules do: paused, the event
// makes nothing.

// theirAutomation is a trigger or step a person made or changed last.
const theirAutomation = "made_for_user_id = ? OR changed_for_user_id = ?"

// automations are the tables pausing holds for beside tasks, one fresh value a
// call: GORM writes into the model it is given.
func automations() []any { return []any{&model.EventTrigger{}, &model.WorkflowStep{}} }

func pauseAutomationsOf(tx *gorm.DB, accountID, personID int64, at time.Time) error {
	for _, m := range automations() {
		// UpdateColumns: GORM would stamp updated_at with its own clock.
		if err := tx.Model(m).Where("user_id = ? AND status <> ?", accountID, pausedStatus).
			Where(theirAutomation, personID, personID).
			UpdateColumns(map[string]any{"status": pausedStatus, "updated_at": at}).Error; err != nil {
			return err
		}
	}
	return nil
}

func countAutomationsToPause(tx *gorm.DB, accountID, personID int64) (int64, error) {
	var total int64
	for _, m := range automations() {
		var n int64
		if err := tx.Model(m).Where("user_id = ? AND status <> ?", accountID, pausedStatus).
			Where(theirAutomation, personID, personID).Count(&n).Error; err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// accountsAutomatedBy are the others' accounts where personID has a trigger or
// step running.
func accountsAutomatedBy(tx *gorm.DB, personID int64) ([]int64, error) {
	var all []int64
	for _, m := range automations() {
		var ids []int64
		if err := tx.Model(m).Distinct("user_id").Where("user_id <> ? AND status <> ?", personID, pausedStatus).
			Where(theirAutomation, personID, personID).Pluck("user_id", &ids).Error; err != nil {
			return nil, err
		}
		all = append(all, ids...)
	}
	return all, nil
}

// madeBy is who makes what the request writes: a signed-in person writes it
// themselves, and everything else is an agent's.
func madeBy(ctx context.Context) string {
	if attribution.Person(ctx) != 0 {
		return "human"
	}
	return "agent"
}

// sameColumns reports whether a and b hold the same value in every one of
// columns, by field name.
func sameColumns(a, b any, columns []string) bool {
	av, bv := reflect.ValueOf(a), reflect.ValueOf(b)
	return !slices.ContainsFunc(columns, func(c string) bool {
		return av.FieldByName(c).Interface() != bv.FieldByName(c).Interface()
	})
}

// PausedAutomations are an account's triggers and steps that are paused, or
// that nobody is known to have made.
type PausedAutomations struct {
	Triggers []model.EventTrigger
	Steps    []model.WorkflowStep
}

// ListPausedAutomations are the account's paused triggers and steps, the
// longest paused first.
func (r *repository) ListPausedAutomations(ctx context.Context, accountID int64, limit int) (PausedAutomations, error) {
	return r.listAutomations(ctx, limit, func(db *gorm.DB) *gorm.DB {
		return db.Where("user_id = ? AND status = ?", accountID, pausedStatus)
	})
}

// ListAgentAutomations are the account's running triggers and steps an agent
// made and nobody is known for.
func (r *repository) ListAgentAutomations(ctx context.Context, accountID int64, limit int) (PausedAutomations, error) {
	return r.listAutomations(ctx, limit, func(db *gorm.DB) *gorm.DB {
		return db.Where("user_id = ? AND status <> ? AND created_by = ? AND made_for_user_id = 0 AND changed_for_user_id = 0", accountID, pausedStatus, "agent")
	})
}

func (r *repository) listAutomations(ctx context.Context, limit int, only func(*gorm.DB) *gorm.DB) (PausedAutomations, error) {
	var out PausedAutomations
	if err := r.conn(ctx).Scopes(only).Order("updated_at, id").Limit(limit).Find(&out.Triggers).Error; err != nil {
		return PausedAutomations{}, err
	}
	if err := r.conn(ctx).Scopes(only).Order("updated_at, id").Limit(limit).Find(&out.Steps).Error; err != nil {
		return PausedAutomations{}, err
	}
	return out, nil
}

// ListAgentSchedules are the account's running schedules an agent made and
// nobody is known for. The scheduler skips an archived workspace's.
func (r *repository) ListAgentSchedules(ctx context.Context, accountID int64, limit int) ([]model.Task, error) {
	var tasks []model.Task
	err := r.conn(ctx).Where("user_id = ? AND status = ? AND created_by = ?", accountID, "cron", "agent").
		Where("made_for_user_id = 0 AND changed_for_user_id = 0 AND created_by_user_id = 0").
		Where("workspace_id NOT IN (?)", r.conn(ctx).Model(&model.Workspace{}).Select("id").Where("user_id = ? AND archived_at IS NOT NULL", accountID)).
		Order("created_at, id").Limit(limit).Find(&tasks).Error
	return tasks, err
}

// CountPausedAutomations is how many triggers and steps wait in the account.
func (r *repository) CountPausedAutomations(ctx context.Context, accountID int64) (int64, error) {
	var total int64
	for _, m := range automations() {
		var n int64
		if err := r.conn(ctx).Model(m).Where("user_id = ? AND status = ?", accountID, pausedStatus).Count(&n).Error; err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// StartPausedAutomations starts the account's paused triggers and steps again,
// as personID's from then on, and answers the ids of those it started. all starts
// every one of them, whatever the lists name.
func (r *repository) StartPausedAutomations(ctx context.Context, accountID, personID int64, triggerIDs, stepIDs []int64, all bool, at time.Time) ([]int64, []int64, error) {
	var triggers, steps []int64
	err := r.change(ctx, func(tx *gorm.DB) error {
		// Somebody who left meanwhile starts none, as with tasks.
		if by, err := withLeft(tx, accountID, people{created: personID}); err != nil || by.gone {
			return cmp.Or(err, error(ErrTaskPaused))
		}
		start := func(m any, ids []int64) ([]int64, error) {
			q := tx.Model(m).Where("user_id = ? AND status = ?", accountID, pausedStatus)
			if !all {
				q = q.Where("id IN ?", ids)
			}
			var held []int64
			if err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Pluck("id", &held).Error; err != nil || len(held) == 0 {
				return nil, err
			}
			return held, tx.Model(m).Where("id IN ?", held).UpdateColumns(map[string]any{
				"status": "", "updated_at": at, "made_for_user_id": personID, "changed_for_user_id": personID,
			}).Error
		}
		var err error
		if triggers, err = start(&model.EventTrigger{}, triggerIDs); err != nil {
			return err
		}
		steps, err = start(&model.WorkflowStep{}, stepIDs)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return triggers, steps, nil
}

// ListLeavers are the people who have left the account and not come back, 0
// for each who has deleted their account since, cleared or not.
func (r *repository) ListLeavers(ctx context.Context, accountID int64) ([]int64, error) {
	var ids []int64
	db := r.conn(ctx)
	err := db.Model(&model.AccountLeaver{}).
		Select("CASE WHEN member_user_id IN (?) THEN 0 ELSE member_user_id END", db.Model(&model.AccountDeletion{}).Select("user_id")).
		Where("user_id = ?", accountID).Order("member_user_id").Scan(&ids).Error
	return ids, err
}

// ListAccountSlackChannels are the channels the account's workspaces are
// connected to.
func (r *repository) ListAccountSlackChannels(ctx context.Context, accountID int64) ([]model.SlackChannelLink, error) {
	db := r.conn(ctx)
	return channelLinks(db, slackLinksThere(db).Where("workspaces.user_id = ? AND slack_workspace_links.slack_channel_id <> ''", accountID))
}
