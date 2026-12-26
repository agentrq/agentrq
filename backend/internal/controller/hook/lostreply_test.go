// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hook

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/hookrunner"
)

// lostReply commits, then fails as if the database's answer never arrived,
// while this server goes on running.
type lostReply struct {
	Repository
	routing, publishing bool
}

func (r *lostReply) RouteHookDelivery(ctx context.Context, d model.HookDelivery, events []model.HookPendingEvent) ([]model.HookPendingEvent, error) {
	kept, err := r.Repository.RouteHookDelivery(ctx, d, events)
	if err == nil && r.routing {
		r.routing = false
		return nil, errBoom
	}
	return kept, err
}

func (r *lostReply) PublishHookDelivery(ctx context.Context, d model.HookDelivery, tasks []model.Task) error {
	err := r.Repository.PublishHookDelivery(ctx, d, tasks)
	if err == nil && r.publishing {
		r.publishing = false
		return errBoom
	}
	return err
}

// onEachDB runs fn with a queue on SQLite, and with one on a database of its
// own on the Postgres AGENTRQ_TEST_POSTGRES_DSN names, when it is set.
func onEachDB(t *testing.T, fn func(t *testing.T, f qFixture)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, qSetup(t)) })
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		return
	}
	t.Run("postgres", func(t *testing.T) {
		open := func(dsn string) *gorm.DB {
			db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if sqlDB, err := db.DB(); err == nil {
					_ = sqlDB.Close()
				}
			})
			return db
		}
		admin, name := open(dsn), fmt.Sprintf("hook_queue_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		fn(t, qSetupOn(t, regSetupOn(t, setupOn(t, open(dsn+" dbname="+name)), false)))
	})
}

// A worker that does not hear of its own commit cannot write the delivery
// back: the tasks of a published one are not made again, and a routed one is
// published rather than queued and found a duplicate of itself.
func TestALostCommitReplyNeitherDoublesNorLosesATask(t *testing.T) {
	for name, repo := range map[string]lostReply{"routing": {routing: true}, "publishing": {publishing: true}} {
		t.Run(name, func(t *testing.T) {
			onEachDB(t, func(t *testing.T, f qFixture) {
				ctx := context.Background()
				f.run.res = hookrunner.Result{Accept: true, Events: []hookrunner.EventOut{{Name: "push", Payload: "p", DedupKey: "run-1"}}}
				id := f.receive(t)
				r := repo
				r.Repository = f.repo
				f.ctl().repo = &r
				f.ctl().drain(ctx)
				// Past every retry and lease.
				for range len(backoff) {
					*f.clock = f.clock.Add(lease + backoff[len(backoff)-1])
					f.ctl().drain(ctx)
				}
				if r.routing || r.publishing {
					t.Fatal("no reply was lost")
				}
				if d, n := f.delivery(t, id), f.tasks(t); d.Status != model.HookDeliveryPublished || n != 1 {
					t.Errorf("delivery = %+v, %d tasks", d, n)
				}
			})
		})
	}
}
