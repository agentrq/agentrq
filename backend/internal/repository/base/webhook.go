// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// CreateWebhook stores a webhook.
func (r *repository) CreateWebhook(ctx context.Context, w model.Webhook) error {
	return r.conn(ctx).Create(&w).Error
}

// CountWebhooks counts a workspace's webhooks.
func (r *repository) CountWebhooks(ctx context.Context, workspaceID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&model.Webhook{}).Where("workspace_id = ?", workspaceID).Count(&n).Error
	return n, err
}

// GetWebhook returns one of a workspace's webhooks, or ErrNotFound.
func (r *repository) GetWebhook(ctx context.Context, id, workspaceID int64) (model.Webhook, error) {
	var w model.Webhook
	err := r.conn(ctx).Where("id = ? AND workspace_id = ?", id, workspaceID).First(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Webhook{}, ErrNotFound
	}
	return w, err
}

// GetWebhookByID returns a webhook whatever its workspace, or ErrNotFound:
// for the delivery workers, never a request.
func (r *repository) GetWebhookByID(ctx context.Context, id int64) (model.Webhook, error) {
	var w model.Webhook
	err := r.conn(ctx).Where("id = ?", id).First(&w).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.Webhook{}, ErrNotFound
	}
	return w, err
}

// ListWebhooks returns a workspace's webhooks, oldest first.
func (r *repository) ListWebhooks(ctx context.Context, workspaceID int64) ([]model.Webhook, error) {
	var ws []model.Webhook
	err := r.conn(ctx).Where("workspace_id = ?", workspaceID).Order("id asc").Find(&ws).Error
	return ws, err
}

// UpdateWebhook saves what a person may change of a webhook, and returns
// ErrNotFound when it is gone. Its delivery outcome is written only by
// RecordWebhookAttempt.
func (r *repository) UpdateWebhook(ctx context.Context, w model.Webhook) error {
	res := r.conn(ctx).Model(&model.Webhook{}).Where("id = ? AND workspace_id = ?", w.ID, w.WorkspaceID).
		Updates(map[string]any{
			"url": w.URL, "description": w.Description, "events": w.Events, "enabled": w.Enabled,
			"disabled_reason": w.DisabledReason, "failing_since": w.FailingSince, "secret": w.Secret,
			"prev_secret": w.PrevSecret, "prev_secret_until": w.PrevSecretUntil, "updated_at": w.UpdatedAt,
		})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// DeleteWebhook removes a webhook and its log, and returns ErrNotFound when
// it is gone.
func (r *repository) DeleteWebhook(ctx context.Context, id, workspaceID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND workspace_id = ?", id, workspaceID).Delete(&model.Webhook{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return tx.Where("webhook_id = ?", id).Delete(&model.WebhookDelivery{}).Error
	})
}

// RecordWebhookAttempt notes an attempt on its webhook: a success clears
// its failure clock, a failure starts it unless it runs. A failure turns
// the webhook off when the clock started before disableBefore, and reports
// true only to the one update that did.
func (r *repository) RecordWebhookAttempt(ctx context.Context, id int64, at time.Time, ok bool, disableBefore time.Time) (bool, error) {
	db := r.conn(ctx)
	if ok {
		return false, db.Model(&model.Webhook{}).Where("id = ?", id).Updates(map[string]any{
			"last_delivery_at": at, "last_status": model.WebhookDeliverySucceeded, "failing_since": nil,
		}).Error
	}
	err := db.Model(&model.Webhook{}).Where("id = ?", id).Updates(map[string]any{
		"last_delivery_at": at, "last_status": model.WebhookDeliveryFailed,
		"failing_since": gorm.Expr("COALESCE(failing_since, ?)", at),
	}).Error
	if err != nil {
		return false, err
	}
	res := db.Model(&model.Webhook{}).
		Where("id = ? AND enabled = ? AND failing_since <= ?", id, true, disableBefore).
		Updates(map[string]any{"enabled": false, "disabled_reason": "failing"})
	return res.RowsAffected > 0, res.Error
}

// CreateWebhookDeliveries stores deliveries.
func (r *repository) CreateWebhookDeliveries(ctx context.Context, ds []model.WebhookDelivery) error {
	if len(ds) == 0 {
		return nil
	}
	return r.conn(ctx).Create(&ds).Error
}

// GetWebhookDelivery returns a delivery, or ErrNotFound.
func (r *repository) GetWebhookDelivery(ctx context.Context, id int64) (model.WebhookDelivery, error) {
	var d model.WebhookDelivery
	err := r.conn(ctx).Where("id = ?", id).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.WebhookDelivery{}, ErrNotFound
	}
	return d, err
}

// ClaimWebhookDelivery counts the next attempt of a pending delivery that
// has had attempts, and reports false, claiming nothing, when another job
// for it claimed it first or it is no longer pending.
func (r *repository) ClaimWebhookDelivery(ctx context.Context, id int64, attempts int16) (bool, error) {
	res := r.conn(ctx).Model(&model.WebhookDelivery{}).
		Where("id = ? AND attempts = ? AND status = ?", id, attempts, model.WebhookDeliveryPending).
		Update("attempts", attempts+1)
	return res.RowsAffected > 0, res.Error
}

// FinishWebhookDelivery writes an attempt's outcome.
func (r *repository) FinishWebhookDelivery(ctx context.Context, d model.WebhookDelivery) error {
	return r.conn(ctx).Model(&model.WebhookDelivery{}).Where("id = ?", d.ID).Updates(map[string]any{
		"status": d.Status, "next_attempt_at": d.NextAttemptAt, "response_status": d.ResponseStatus,
		"response_body": d.ResponseBody, "error": d.Error, "duration_ms": d.DurationMs, "history": d.History,
	}).Error
}

// ListWebhookDeliveries returns a page of a webhook's log, newest first,
// before beforeID when it is not 0.
func (r *repository) ListWebhookDeliveries(ctx context.Context, webhookID, beforeID int64, limit int) ([]model.WebhookDelivery, error) {
	q := r.conn(ctx).Where("webhook_id = ?", webhookID)
	if beforeID != 0 {
		q = q.Where("id < ?", beforeID)
	}
	var ds []model.WebhookDelivery
	err := q.Order("id desc").Limit(limit).Find(&ds).Error
	return ds, err
}

// ListPendingWebhookDeliveries returns a page of the deliveries still
// pending, by id, after afterID. The payload is left out: the worker reads
// it when it claims one.
func (r *repository) ListPendingWebhookDeliveries(ctx context.Context, afterID int64, limit int) ([]model.WebhookDelivery, error) {
	var ds []model.WebhookDelivery
	err := r.conn(ctx).Select("id", "attempts", "next_attempt_at").
		Where("status = ? AND id > ?", model.WebhookDeliveryPending, afterID).
		Order("id asc").Limit(limit).Find(&ds).Error
	return ds, err
}

// DeleteWebhookDeliveriesBefore deletes the deliveries made before a time
// that are no longer being tried.
func (r *repository) DeleteWebhookDeliveriesBefore(ctx context.Context, before time.Time) error {
	return r.conn(ctx).Where("created_at < ? AND status <> ?", before, model.WebhookDeliveryPending).
		Delete(&model.WebhookDelivery{}).Error
}

// DeleteOrphanWebhooks removes the webhooks of workspaces that are gone,
// with their logs, once none of their deliveries is still being tried. A
// workspace's delete leaves its webhooks, so they are sent the
// workspace.deleted event.
func (r *repository) DeleteOrphanWebhooks(ctx context.Context) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		live := tx.Model(&model.Workspace{}).Select("1").Where("workspaces.id = webhooks.workspace_id")
		pending := tx.Model(&model.WebhookDelivery{}).Select("1").
			Where("webhook_deliveries.webhook_id = webhooks.id AND webhook_deliveries.status = ?", model.WebhookDeliveryPending)
		var ids []int64
		if err := tx.Model(&model.Webhook{}).Where("NOT EXISTS (?) AND NOT EXISTS (?)", live, pending).
			Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
			return err
		}
		if err := tx.Where("webhook_id IN ?", ids).Delete(&model.WebhookDelivery{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", ids).Delete(&model.Webhook{}).Error
	})
}

// PanoDocWorkspace is the workspace that last wrote one of an account's
// Pano docs, or else wrote it first; 0 when no workspace did, and
// ErrNotFound when the doc is gone.
func (r *repository) PanoDocWorkspace(ctx context.Context, userID, id int64) (int64, error) {
	var d model.PanoDoc
	err := r.conn(ctx).Select("created_by_workspace_id", "updated_by_workspace_id").
		Where("id = ? AND user_id = ?", id, userID).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if d.UpdatedByWorkspaceID != 0 {
		return d.UpdatedByWorkspaceID, nil
	}
	return d.CreatedByWorkspaceID, nil
}
