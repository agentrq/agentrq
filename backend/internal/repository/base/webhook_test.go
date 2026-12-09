// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func webhookRepo(t *testing.T) (*gorm.DB, Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Webhook{}, &model.WebhookDelivery{}, &model.Workspace{}, &model.PanoDoc{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db, New(&mockDB{db: db})
}

func testWebhook(id, workspaceID int64) model.Webhook {
	return model.Webhook{
		ID: id, WorkspaceID: workspaceID, UserID: 1, URL: "https://example.com/hook", Events: `["*"]`,
		Secret: "s", Enabled: true,
	}
}

func testDelivery(id, webhookID int64, status int16, createdAt time.Time) model.WebhookDelivery {
	return model.WebhookDelivery{ID: id, WebhookID: webhookID, EventType: 1, Status: status, CreatedAt: createdAt}
}

func webhookFailOn(table string, failing error) func(*gorm.DB) {
	return func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			_ = tx.AddError(failing)
		}
	}
}

func TestWebhookCRUD(t *testing.T) {
	_, r := webhookRepo(t)
	ctx := context.Background()

	if _, err := r.GetWebhook(ctx, 1, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetWebhook on nothing = %v", err)
	}
	if _, err := r.GetWebhookByID(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetWebhookByID on nothing = %v", err)
	}
	for _, w := range []model.Webhook{testWebhook(2, 10), testWebhook(1, 10), testWebhook(3, 11)} {
		if err := r.CreateWebhook(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.CountWebhooks(ctx, 10); err != nil || n != 2 {
		t.Fatalf("CountWebhooks = %d, %v", n, err)
	}
	ws, err := r.ListWebhooks(ctx, 10)
	if err != nil || len(ws) != 2 || ws[0].ID != 1 || ws[1].ID != 2 {
		t.Fatalf("ListWebhooks = %+v, %v", ws, err)
	}
	if _, err := r.GetWebhook(ctx, 3, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("another workspace's webhook: err = %v", err)
	}
	if w, err := r.GetWebhook(ctx, 3, 11); err != nil || w.WorkspaceID != 11 {
		t.Errorf("GetWebhook = %+v, %v", w, err)
	}
	if w, err := r.GetWebhookByID(ctx, 3); err != nil || w.WorkspaceID != 11 {
		t.Errorf("GetWebhookByID = %+v, %v", w, err)
	}

	until := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	up := testWebhook(1, 10)
	up.URL, up.Description, up.Events, up.Enabled = "https://example.org/x", "d", `["task.created"]`, false
	up.PrevSecret, up.PrevSecretUntil, up.Secret = "old", &until, "new"
	if err := r.UpdateWebhook(ctx, up); err != nil {
		t.Fatal(err)
	}
	got, _ := r.GetWebhook(ctx, 1, 10)
	if got.URL != up.URL || got.Description != "d" || got.Events != up.Events || got.Enabled ||
		got.Secret != "new" || got.PrevSecret != "old" || got.PrevSecretUntil == nil || !got.PrevSecretUntil.Equal(until) {
		t.Errorf("after UpdateWebhook = %+v", got)
	}
	gone := testWebhook(1, 11) // the right id, another workspace
	if err := r.UpdateWebhook(ctx, gone); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateWebhook of another workspace's = %v", err)
	}
}

func TestDeleteWebhookDeletesItsDeliveries(t *testing.T) {
	db, r := webhookRepo(t)
	ctx := context.Background()
	now := time.Now()
	_ = r.CreateWebhook(ctx, testWebhook(1, 10))
	_ = r.CreateWebhook(ctx, testWebhook(2, 10))
	if err := r.CreateWebhookDeliveries(ctx, []model.WebhookDelivery{
		testDelivery(1, 1, model.WebhookDeliveryNotSent, now),
		testDelivery(2, 1, 200, now),
		testDelivery(3, 2, 200, now),
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteWebhook(ctx, 1, 11); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteWebhook from another workspace = %v", err)
	}
	if err := r.DeleteWebhook(ctx, 9, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteWebhook of an unknown one = %v", err)
	}
	if err := r.DeleteWebhook(ctx, 1, 10); err != nil {
		t.Fatal(err)
	}
	var left []int64
	db.Model(&model.WebhookDelivery{}).Order("id").Pluck("id", &left)
	if len(left) != 1 || left[0] != 3 {
		t.Errorf("deliveries left = %v, want [3]", left)
	}
	if _, err := r.GetWebhookByID(ctx, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted webhook still read: %v", err)
	}
}

func TestDeleteWebhookFails(t *testing.T) {
	failing := errors.New("injected")
	db, r := webhookRepo(t)
	_ = r.CreateWebhook(context.Background(), testWebhook(1, 10))
	_ = db.Callback().Delete().Before("gorm:delete").Register("fail", webhookFailOn("addon_webhook_webhooks", failing))
	if err := r.DeleteWebhook(context.Background(), 1, 10); !errors.Is(err, failing) {
		t.Errorf("DeleteWebhook = %v", err)
	}
}

func TestRecordWebhookAttempt(t *testing.T) {
	_, r := webhookRepo(t)
	ctx := context.Background()
	_ = r.CreateWebhook(ctx, testWebhook(1, 10))
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	// A first failure starts the clock; a later one keeps it.
	if off, err := r.RecordWebhookAttempt(ctx, 1, t0, false, t0.Add(-time.Hour)); err != nil || off {
		t.Fatalf("first failure = %v, %v", off, err)
	}
	w, _ := r.GetWebhookByID(ctx, 1)
	if w.FailingSince == nil || !w.FailingSince.Equal(t0) || w.LastStatus != model.WebhookDeliveryFailed || !w.Enabled {
		t.Fatalf("after a failure = %+v", w)
	}
	t1 := t0.Add(time.Hour)
	if off, err := r.RecordWebhookAttempt(ctx, 1, t1, false, t0.Add(-time.Minute)); err != nil || off {
		t.Fatalf("second failure = %v, %v", off, err)
	}
	w, _ = r.GetWebhookByID(ctx, 1)
	if !w.FailingSince.Equal(t0) || w.LastDeliveryAt == nil || !w.LastDeliveryAt.Equal(t1) {
		t.Fatalf("second failure moved the clock: %+v", w)
	}

	// A success clears it.
	if off, err := r.RecordWebhookAttempt(ctx, 1, t1, true, t1); err != nil || off {
		t.Fatalf("success = %v, %v", off, err)
	}
	w, _ = r.GetWebhookByID(ctx, 1)
	if w.FailingSince != nil || w.LastStatus != model.WebhookDeliverySucceeded {
		t.Fatalf("after a success = %+v", w)
	}

	// A failure whose clock started at or before disableBefore turns it off,
	// and says so once.
	t2 := t1.Add(time.Hour)
	if off, err := r.RecordWebhookAttempt(ctx, 1, t2, false, t2); err != nil || !off {
		t.Fatalf("failing past the limit = %v, %v", off, err)
	}
	w, _ = r.GetWebhookByID(ctx, 1)
	if w.Enabled || w.DisabledReason != "failing" {
		t.Fatalf("not turned off: %+v", w)
	}
	if off, err := r.RecordWebhookAttempt(ctx, 1, t2.Add(time.Minute), false, t2.Add(time.Minute)); err != nil || off {
		t.Fatalf("a second disabling failure = %v, %v", off, err)
	}
}

func TestRecordWebhookAttemptFails(t *testing.T) {
	failing := errors.New("injected")
	db, r := webhookRepo(t)
	_ = r.CreateWebhook(context.Background(), testWebhook(1, 10))
	_ = db.Callback().Update().Before("gorm:update").Register("fail", webhookFailOn("addon_webhook_webhooks", failing))
	if off, err := r.RecordWebhookAttempt(context.Background(), 1, time.Now(), false, time.Now()); !errors.Is(err, failing) || off {
		t.Errorf("RecordWebhookAttempt = %v, %v", off, err)
	}
}

func TestWebhookDeliveries(t *testing.T) {
	db, r := webhookRepo(t)
	ctx := context.Background()
	if err := r.CreateWebhookDeliveries(ctx, nil); err != nil {
		t.Fatalf("CreateWebhookDeliveries(nil) = %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var ds []model.WebhookDelivery
	for i := int64(1); i <= 5; i++ {
		ds = append(ds, testDelivery(i, 1, model.WebhookDeliveryNotSent, now))
	}
	ds = append(ds, testDelivery(6, 2, model.WebhookDeliveryNotSent, now))
	if err := r.CreateWebhookDeliveries(ctx, ds); err != nil {
		t.Fatal(err)
	}

	if err := r.SetWebhookDeliveryStatus(ctx, 1, 503); err != nil {
		t.Fatal(err)
	}
	if err := r.SetWebhookDeliveryStatus(ctx, 2, model.WebhookDeliveryNoAnswer); err != nil {
		t.Fatal(err)
	}
	var statuses []int16
	db.Model(&model.WebhookDelivery{}).Order("id").Pluck("status", &statuses)
	if want := []int16{503, -1, 0, 0, 0, 0}; fmt.Sprint(statuses) != fmt.Sprint(want) {
		t.Errorf("statuses = %v, want %v", statuses, want)
	}

	// A webhook's log, newest first, paged by beforeID.
	page, err := r.ListWebhookDeliveries(ctx, 1, 0, 2)
	if err != nil || len(page) != 2 || page[0].ID != 5 || page[1].ID != 4 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	page, err = r.ListWebhookDeliveries(ctx, 1, 4, 10)
	if err != nil || len(page) != 3 || page[0].ID != 3 || page[2].ID != 1 || page[2].Status != 503 || page[2].EventType != 1 {
		t.Fatalf("page before 4 = %+v, %v", page, err)
	}
}

func TestDeleteWebhookDeliveriesBefore(t *testing.T) {
	db, r := webhookRepo(t)
	ctx := context.Background()
	old, recent := time.Now().Add(-4*24*time.Hour), time.Now()
	_ = r.CreateWebhookDeliveries(ctx, []model.WebhookDelivery{
		testDelivery(1, 1, 200, old),
		testDelivery(2, 1, model.WebhookDeliveryNotSent, old),
		testDelivery(3, 1, 200, recent),
	})
	if err := r.DeleteWebhookDeliveriesBefore(ctx, time.Now().Add(-3*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var left []int64
	db.Model(&model.WebhookDelivery{}).Order("id").Pluck("id", &left)
	if len(left) != 1 || left[0] != 3 {
		t.Errorf("left = %v, want [3]", left)
	}
}

func TestDeleteOrphanWebhooks(t *testing.T) {
	db, r := webhookRepo(t)
	ctx := context.Background()
	quiet := time.Now().Add(-24 * time.Hour)
	if err := r.DeleteOrphanWebhooks(ctx, quiet); err != nil {
		t.Fatalf("with no webhooks = %v", err)
	}
	if err := db.Create(&model.Workspace{ID: 10, UserID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, w := range []model.Webhook{testWebhook(1, 10), testWebhook(2, 20), testWebhook(3, 30)} {
		_ = r.CreateWebhook(ctx, w)
	}
	_ = r.CreateWebhookDeliveries(ctx, []model.WebhookDelivery{
		testDelivery(1, 1, 200, now),
		testDelivery(2, 2, 500, now),                    // still being retried: keeps orphan 2
		testDelivery(3, 3, 200, now.Add(-25*time.Hour)), // past its retries: goes with orphan 3
		testDelivery(4, 3, 500, now.Add(-30*time.Hour)),
	})
	if err := r.DeleteOrphanWebhooks(ctx, quiet); err != nil {
		t.Fatal(err)
	}
	var hooks, dels []int64
	db.Model(&model.Webhook{}).Order("id").Pluck("id", &hooks)
	db.Model(&model.WebhookDelivery{}).Order("id").Pluck("id", &dels)
	if len(hooks) != 2 || hooks[0] != 1 || hooks[1] != 2 {
		t.Errorf("webhooks left = %v, want [1 2]", hooks)
	}
	if len(dels) != 2 || dels[0] != 1 || dels[1] != 2 {
		t.Errorf("deliveries left = %v, want [1 2]", dels)
	}
	// Nothing orphaned now: a no-op.
	if err := r.DeleteOrphanWebhooks(ctx, quiet); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteOrphanWebhooksFails(t *testing.T) {
	failing := errors.New("injected")
	ctx := context.Background()
	seed := func(t *testing.T) (*gorm.DB, Repository) {
		db, r := webhookRepo(t)
		_ = r.CreateWebhook(ctx, testWebhook(3, 30))
		_ = r.CreateWebhookDeliveries(ctx, []model.WebhookDelivery{testDelivery(1, 3, 200, time.Now().Add(-48*time.Hour))})
		return db, r
	}

	db, r := seed(t)
	_ = db.Callback().Query().Before("gorm:query").Register("fail", webhookFailOn("addon_webhook_webhooks", failing))
	if err := r.DeleteOrphanWebhooks(ctx, time.Now().Add(-24*time.Hour)); !errors.Is(err, failing) {
		t.Errorf("with the read failing = %v", err)
	}

	db, r = seed(t)
	_ = db.Callback().Delete().Before("gorm:delete").Register("fail", webhookFailOn("addon_webhook_webhook_deliveries", failing))
	if err := r.DeleteOrphanWebhooks(ctx, time.Now().Add(-24*time.Hour)); !errors.Is(err, failing) {
		t.Errorf("with the deliveries' delete failing = %v", err)
	}
	if _, err := r.GetWebhookByID(ctx, 3); err != nil {
		t.Errorf("the webhook went though its deliveries' delete failed: %v", err)
	}
}

func TestPanoDocWorkspace(t *testing.T) {
	db, r := webhookRepo(t)
	ctx := context.Background()
	for _, d := range []model.PanoDoc{
		{ID: 1, UserID: 7, CreatedByWorkspaceID: 10, UpdatedByWorkspaceID: 11},
		{ID: 2, UserID: 7, CreatedByWorkspaceID: 10},
		{ID: 3, UserID: 7},
	} {
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		user, id, want int64
		err            error
	}{
		{7, 1, 11, nil},
		{7, 2, 10, nil},
		{7, 3, 0, nil},
		{8, 1, 0, ErrNotFound},
		{7, 9, 0, ErrNotFound},
	} {
		got, err := r.PanoDocWorkspace(ctx, tc.user, tc.id)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("PanoDocWorkspace(%d, %d) = %d, %v; want %d, %v", tc.user, tc.id, got, err, tc.want, tc.err)
		}
	}

	failing := errors.New("injected")
	_ = db.Callback().Query().Before("gorm:query").Register("fail", webhookFailOn("pano_docs", failing))
	if _, err := r.PanoDocWorkspace(ctx, 7, 1); !errors.Is(err, failing) {
		t.Errorf("with the read failing = %v", err)
	}
}
