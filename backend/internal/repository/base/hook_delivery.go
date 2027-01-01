// Copyright 2027 Contextual, Inc. https://agentrq.com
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
)

// GetHookRegistrationByID returns a registration whatever its account, for
// a request to its URL, or ErrNotFound.
func (r *repository) GetHookRegistrationByID(ctx context.Context, id int64) (model.HookRegistration, error) {
	var reg model.HookRegistration
	err := r.conn(ctx).Where("id = ?", id).First(&reg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.HookRegistration{}, ErrNotFound
	}
	return reg, err
}

// CreateHookDelivery queues a request.
func (r *repository) CreateHookDelivery(ctx context.Context, d model.HookDelivery) error {
	return r.conn(ctx).Create(&d).Error
}

// CountQueuedHookDeliveries counts a registration's requests waiting to be
// processed.
func (r *repository) CountQueuedHookDeliveries(ctx context.Context, registrationID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&model.HookDelivery{}).
		Where("registration_id = ? AND status = ?", registrationID, model.HookDeliveryQueued).Count(&n).Error
	return n, err
}

// ListDueHookDeliveries returns up to limit deliveries a worker may claim at
// now, earliest first, each with its hook: queued ones due, and processing or
// routed ones whose lease has ended. Those of busyHooks are left out, so a
// hook this instance has enough of at work holds back no other.
func (r *repository) ListDueHookDeliveries(ctx context.Context, now time.Time, busyHooks []int64, limit int) ([]model.DueHookDelivery, error) {
	var ds []model.DueHookDelivery
	q := r.conn(ctx).Model(&model.HookDelivery{}).
		Select("hook_deliveries.id, hook_deliveries.status, hook_deliveries.claims, COALESCE(hook_registrations.hook_id, 0) AS hook_id").
		Joins("LEFT JOIN hook_registrations ON hook_registrations.id = hook_deliveries.registration_id").
		Where("hook_deliveries.status IN ? AND hook_deliveries.next_attempt_at <= ?",
			[]int16{model.HookDeliveryQueued, model.HookDeliveryProcessing, model.HookDeliveryRouted}, now)
	if len(busyHooks) > 0 {
		q = q.Where("COALESCE(hook_registrations.hook_id, 0) NOT IN ?", busyHooks)
	}
	err := q.Order("hook_deliveries.next_attempt_at").Limit(limit).Scan(&ds).Error
	return ds, err
}

// ReleaseHookDelivery gives up a claim a stopping worker cannot finish, so the
// delivery is due at once: an attempt cut short goes back to the queue and is
// not counted. It does nothing once the delivery has been claimed again.
func (r *repository) ReleaseHookDelivery(ctx context.Context, id int64, claims int32, now time.Time) error {
	return r.release(ctx, id, claims, map[string]any{"next_attempt_at": now})
}

// HoldHookDelivery gives up a claim as ReleaseHookDelivery does, on a delivery
// of a closed account, which is due at until and marked as held.
func (r *repository) HoldHookDelivery(ctx context.Context, id int64, claims int32, until time.Time) error {
	return r.release(ctx, id, claims, map[string]any{"next_attempt_at": until, "held_until": until, "error": model.HookDeliveryHeld})
}

func (r *repository) release(ctx context.Context, id int64, claims int32, set map[string]any) error {
	set["attempts"] = gorm.Expr("CASE WHEN status = ? THEN attempts - 1 ELSE attempts END", model.HookDeliveryProcessing)
	set["status"] = gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END", model.HookDeliveryProcessing, model.HookDeliveryQueued)
	return r.conn(ctx).Model(&model.HookDelivery{}).
		Where("id = ? AND claims = ? AND status IN ?", id, claims, []int16{model.HookDeliveryProcessing, model.HookDeliveryRouted}).
		Updates(set).Error
}

// PublishHookDelivery stores the tasks a routed delivery's events make and
// marks it published, in one transaction, so a stop leaves either all of
// them or none, and none is made twice. It returns ErrLeaseLost, storing
// nothing, when the delivery has been claimed since d was read.
func (r *repository) PublishHookDelivery(ctx context.Context, d model.HookDelivery, tasks []model.Task) error {
	d.Status, d.Pending, d.Error = model.HookDeliveryPublished, nil, ""
	return r.change(ctx, func(tx *gorm.DB) error {
		// The mark first: it holds the row against another claim until the
		// tasks are in.
		if err := saveHookDelivery(tx, d); err != nil {
			return err
		}
		return createTasks(tx, tasks)
	})
}

// ListHooksInUse returns up to limit hooks that are on and have a
// registration that is on, the built-in ones first.
func (r *repository) ListHooksInUse(ctx context.Context, limit int) ([]model.Hook, error) {
	used := r.conn(ctx).Model(&model.HookRegistration{}).Select("hook_id").Where("enabled = ?", true)
	var hooks []model.Hook
	err := r.conn(ctx).Where("enabled = ? AND id IN (?)", true, used).Order("user_id, id").Limit(limit).Find(&hooks).Error
	return hooks, err
}

// Both claims take a delivery only while it has been claimed claims times, so
// the winner knows its claim is claims+1.
//
// ClaimHookDelivery takes a queued delivery that is due, or one whose
// processing lease has ended, for one attempt lasting until leaseUntil.
// False means another worker has it, or it is not due.
func (r *repository) ClaimHookDelivery(ctx context.Context, id int64, claims int32, now, leaseUntil time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.HookDelivery{}).
		Where("id = ? AND claims = ? AND status IN ? AND next_attempt_at <= ?", id, claims, []int16{model.HookDeliveryQueued, model.HookDeliveryProcessing}, now).
		Updates(map[string]any{"status": model.HookDeliveryProcessing, "next_attempt_at": leaseUntil, "attempts": gorm.Expr("attempts + 1"), "claims": gorm.Expr("claims + 1")})
	return res.RowsAffected == 1, res.Error
}

// ClaimRoutedHookDelivery takes a routed delivery whose lease has ended, to
// publish its pending events, until leaseUntil. It is not another attempt,
// but it is another claim, so the worker whose lease ended writes nothing.
func (r *repository) ClaimRoutedHookDelivery(ctx context.Context, id int64, claims int32, now, leaseUntil time.Time) (bool, error) {
	res := r.conn(ctx).Model(&model.HookDelivery{}).
		Where("id = ? AND claims = ? AND status = ? AND next_attempt_at <= ?", id, claims, model.HookDeliveryRouted, now).
		Updates(map[string]any{"next_attempt_at": leaseUntil, "claims": gorm.Expr("claims + 1")})
	return res.RowsAffected == 1, res.Error
}

// GetHookDelivery returns a delivery, or ErrNotFound.
func (r *repository) GetHookDelivery(ctx context.Context, id int64) (model.HookDelivery, error) {
	var d model.HookDelivery
	err := r.conn(ctx).Where("id = ?", id).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.HookDelivery{}, ErrNotFound
	}
	return d, err
}

// UpdateHookDelivery saves what processing a delivery decided: its status,
// next attempt, request, pending events, event names, error and duration.
// It returns ErrLeaseLost when the delivery has been claimed since d was read,
// or has already moved past what d says.
func (r *repository) UpdateHookDelivery(ctx context.Context, d model.HookDelivery) error {
	return saveHookDelivery(r.conn(ctx), d)
}

// saveHookDelivery writes d only while its claim is still the latest: every
// claim counts one and none is ever undone, so a worker whose lease ended
// and was claimed again writes nothing.
//
// Nor does it take back a routed or a published delivery. A commit whose reply was lost
// looks like a failure to its own worker, under the same claim: a published
// row is never written over, and only a routed or a published write goes over
// a routed one. Writing it back would make its tasks twice, or queue it to be
// marked a duplicate of itself and lose them.
func saveHookDelivery(db *gorm.DB, d model.HookDelivery) error {
	q := db.Model(&model.HookDelivery{ID: d.ID}).Where("claims = ? AND status <> ?", d.Claims, model.HookDeliveryPublished)
	if d.Status != model.HookDeliveryRouted && d.Status != model.HookDeliveryPublished {
		q = q.Where("status <> ?", model.HookDeliveryRouted)
	}
	res := q.Select("status", "next_attempt_at", "request", "pending", "event_names", "error", "duration_ms").
		Updates(&d)
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrLeaseLost
	}
	return res.Error
}

// DeleteHookDelivery removes a delivery while its claim is still the latest,
// or returns ErrLeaseLost.
func (r *repository) DeleteHookDelivery(ctx context.Context, d model.HookDelivery) error {
	res := r.conn(ctx).Where("id = ? AND claims = ?", d.ID, d.Claims).Delete(&model.HookDelivery{})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrLeaseLost
	}
	return res.Error
}

// RouteHookDelivery commits a delivery's events in one transaction: it marks
// each dedup key, keeping only the events whose key is new or that have
// none, stores those as pending and clears the request. The delivery is
// routed, or a duplicate when nothing is kept. It returns the events kept,
// or ErrLeaseLost, keeping no dedup key, when another worker has claimed the
// delivery since d was read.
func (r *repository) RouteHookDelivery(ctx context.Context, d model.HookDelivery, events []model.HookPendingEvent) ([]model.HookPendingEvent, error) {
	kept := []model.HookPendingEvent{}
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		kept = kept[:0]
		for _, e := range events {
			if e.DedupKey != "" {
				res := tx.Clauses(clause.OnConflict{DoNothing: true}).
					Create(&model.HookDeliveryKey{RegistrationID: d.RegistrationID, DedupKey: e.DedupKey, CreatedAt: d.ReceivedAt})
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					continue
				}
			}
			kept = append(kept, e)
		}
		d.Status, d.Request, d.Pending = model.HookDeliveryRouted, nil, nil
		if len(kept) == 0 {
			d.Status = model.HookDeliveryDuplicate
		} else {
			d.Pending, _ = json.Marshal(kept) // plain data
		}
		names := make([]string, len(kept))
		for i, e := range kept {
			names[i] = e.HookEvent
		}
		b, _ := json.Marshal(names)
		d.EventNames = string(b)
		return saveHookDelivery(tx, d)
	})
	if err != nil {
		return nil, err
	}
	return kept, nil
}

// ListHookDeliveries returns up to limit of a registration's deliveries
// older than beforeID (0 for the newest), newest first, without their
// request or pending events.
func (r *repository) ListHookDeliveries(ctx context.Context, registrationID, userID, beforeID int64, limit int) ([]model.HookDelivery, error) {
	var ds []model.HookDelivery
	q := r.conn(ctx).Omit("request", "pending").Where("registration_id = ? AND user_id = ?", registrationID, userID)
	if beforeID > 0 {
		q = q.Where("id < ?", beforeID)
	}
	err := q.Order("id desc").Limit(limit).Find(&ds).Error
	return ds, err
}

// ListLatestHookDeliveries returns the newest delivery of each of an
// account's registrations that has one, without its request or pending
// events. Each is found through the registration's own index, newest first,
// so an account's long delivery log is never read whole.
func (r *repository) ListLatestHookDeliveries(ctx context.Context, userID int64) ([]model.HookDelivery, error) {
	newest := r.conn(ctx).Model(&model.HookRegistration{}).
		Select("(SELECT d.id FROM hook_deliveries d WHERE d.registration_id = hook_registrations.id ORDER BY d.id DESC LIMIT 1)").
		Where("hook_registrations.user_id = ?", userID)
	var ds []model.HookDelivery
	err := r.conn(ctx).Omit("request", "pending").Where("id IN (?)", newest).Find(&ds).Error
	return ds, err
}

// ReplayHookDelivery queues a failed delivery again, due at now, with its
// attempts back to none but its claims kept, and returns ErrNotFound when
// there is none to replay. A failed delivery keeps its request until the
// retention deletes it.
func (r *repository) ReplayHookDelivery(ctx context.Context, id, registrationID, userID int64, now time.Time) error {
	res := r.conn(ctx).Model(&model.HookDelivery{}).
		Where("id = ? AND registration_id = ? AND user_id = ? AND status = ?", id, registrationID, userID, model.HookDeliveryFailed).
		Updates(map[string]any{"status": model.HookDeliveryQueued, "attempts": 0, "next_attempt_at": now, "error": ""})
	if res.Error == nil && res.RowsAffected == 0 {
		return ErrNotFound
	}
	return res.Error
}

// DeleteHookDeliveriesBefore removes the deliveries received, and the dedup
// keys made, before the retention's start, and returns how many deliveries
// went. One held for a closed account since then stays while it is unfinished,
// and so do its registration's keys: two copies of one request may both be
// held, and the second must still find the first's.
func (r *repository) DeleteHookDeliveriesBefore(ctx context.Context, before time.Time) (int64, error) {
	unfinished := []int16{model.HookDeliveryQueued, model.HookDeliveryProcessing, model.HookDeliveryRouted}
	res := r.conn(ctx).Where("received_at < ? AND (status NOT IN ? OR held_until IS NULL OR held_until < ?)", before, unfinished, before).
		Delete(&model.HookDelivery{})
	if res.Error != nil {
		return 0, res.Error
	}
	held := r.conn(ctx).Model(&model.HookDelivery{}).Select("registration_id").Where("held_until >= ? AND status IN ?", before, unfinished)
	return res.RowsAffected, r.conn(ctx).Where("created_at < ? AND registration_id NOT IN (?)", before, held).Delete(&model.HookDeliveryKey{}).Error
}
