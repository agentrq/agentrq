// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A delivery waiting from before a start is published only once the add-ons
// have started (and so once the server's own listeners, set up before them,
// hear of its tasks).
func TestWaitingDeliveriesAreNotPublishedBeforeTheAddOnsStart(t *testing.T) {
	var started atomic.Bool
	fired := make(chan bool, 1)
	p := (&probe{}).addOn()
	p.Models = nil
	p.Build = func(addon.Host) (addon.Parts, error) {
		return addon.Parts{
			Triggers: &addon.TriggerTarget{Kind: "box",
				Check: func(context.Context, addon.Trigger) error { return nil },
				Fire: func(context.Context, addon.Trigger, string, string) error {
					fired <- started.Load()
					return nil
				}},
			Start: func(context.Context) error {
				time.Sleep(500 * time.Millisecond) // long enough for a worker to run
				started.Store(true)
				return nil
			},
		}, nil
	}
	withAddOns(t, p)
	cfg := testConfig(t, probeOn(t))

	db, err := gorm.Open(sqlite.Open(os.Getenv("AGENTRQ_SQLITE_DSN")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Event{}, &model.EventTrigger{}, &model.HookDelivery{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{
		&model.Event{ID: 1, UserID: 5, Name: "e"},
		&model.EventTrigger{ID: 2, UserID: 5, EventID: 1, TargetKind: "box", TargetID: 3, Title: "made"},
		&model.HookDelivery{ID: 3, RegistrationID: 4, UserID: 5, ReceivedAt: time.Now(), Status: model.HookDeliveryRouted,
			NextAttemptAt: time.Now().Add(-time.Hour), Pending: []byte(`[{"hookEvent":"e","eventId":1}]`), EventNames: "[]"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	sqlDB, _ := db.DB()
	_ = sqlDB.Close()

	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	select {
	case after := <-fired:
		if !after {
			t.Error("the add-on made its work before it had started")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting delivery was not published")
	}
}
