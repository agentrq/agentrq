// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/addonevent"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

type sqliteConn struct{ db *gorm.DB }

func (c sqliteConn) Conn(context.Context) *gorm.DB { return c.db }
func (c sqliteConn) Close(context.Context)         {}

// freshPostgres is an empty database on AGENTRQ_TEST_POSTGRES_DSN's server,
// dropped when the test ends.
func freshPostgres(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	name := fmt.Sprintf("teamlive_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		sqlDB, _ := admin.DB()
		sqlDB.Close()
	})
	return dsn + " dbname=" + name
}

func openPostgres(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		sqlDB.Close()
	})
	return db
}

// busLive is the add-on API over bus, as the server's host gives it: Live
// on the user's account stream, and LiveTask as the server's own stream
// builds a task's event, from repo.
func busLive(bus *eventbus.Bus, repo livestream.TaskReader) Live {
	return Live{
		Live: func(userID int64, e addon.LiveEvent) {
			scope := ""
			if e.Scope != 0 {
				scope = monoflake.ID(e.Scope).String()
			}
			bus.Publish(0, monoflake.ID(userID).String(), eventbus.Event{Type: e.Type, Scope: scope, Payload: e.Payload})
		},
		Listening:    func(userID int64) bool { return bus.Listening(monoflake.ID(userID).String()) },
		AnyListening: bus.AnyListening,
		LiveTask: func(ctx context.Context, e addon.Event) (addon.LiveTask, error) {
			res, _ := addonevent.ResourceNamed(e.Resource)
			action := map[string]entity.Action{"task.updated": entity.ActionTaskUpdate, "task.deleted": entity.ActionTaskDelete, "message.created": entity.ActionMessageCreate}[e.Type]
			evt, ws, err := livestream.TaskEvent(ctx, repo, nil, entity.CRUDEvent{Action: action, WorkspaceID: e.WorkspaceID, ResourceType: res, ResourceID: e.ResourceID})
			if err != nil || evt.Type == "" {
				return addon.LiveTask{}, err
			}
			payload, err := json.Marshal(evt.Payload)
			return addon.LiveTask{Type: evt.Type, WorkspaceID: ws, Payload: payload}, err
		},
	}
}
