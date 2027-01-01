// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

type conn struct{ db *gorm.DB }

func (c conn) Conn(ctx context.Context) *gorm.DB { return c.db.WithContext(ctx) }
func (c conn) Close(context.Context)             {}

// Only a fork has a parent: a workspace that is none, or is gone, is left out.
func TestForkParents(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	r := New(conn{db})
	if _, err := r.ForkParents(t.Context(), []int64{1}); err == nil {
		t.Error("no error with no workspaces table")
	}
	if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&[]model.Workspace{{ID: 1, Name: "a"}, {ID: 2, Name: "a-fork", ForkOfID: 1}, {ID: 3, Name: "a-fork2", ForkOfID: 1}}).Error; err != nil {
		t.Fatal(err)
	}
	parents, err := r.ForkParents(t.Context(), []int64{1, 2, 4})
	if err != nil || len(parents) != 1 || parents[2] != 1 {
		t.Errorf("the parents are %v, %v, want 2's to be 1", parents, err)
	}
}

// A client and an action's id are written once: the first one stays.
func TestRepository(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "t.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Telemetry{}, &model.MCPClient{}, &model.TelemetryAddOnAction{}); err != nil {
		t.Fatal(err)
	}
	r, ctx := New(conn{db}), t.Context()

	if err := r.AddRecords(ctx, []model.Telemetry{{UserID: 1, Action: 1}, {UserID: 2, Action: 1}}); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := db.Model(&model.Telemetry{}).Count(&n).Error; err != nil || n != 2 {
		t.Errorf("%d records, %v", n, err)
	}

	for _, name := range []string{"first", "second"} {
		if err := r.AddMCPClient(ctx, model.MCPClient{ID: 7, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	var client model.MCPClient
	if err := db.Take(&client, 7).Error; err != nil || client.Name != "first" {
		t.Errorf("the client is %+v, %v", client, err)
	}

	for _, actions := range [][]model.TelemetryAddOnAction{{{ID: 2, Name: "b"}, {ID: 1, Name: "a"}}, {{ID: 1, Name: "c"}, {ID: 3, Name: "d"}}} {
		if err := r.AddAddOnActions(ctx, actions); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := r.AddOnActions(ctx)
	if err != nil || len(rows) != 3 || rows[0].Name != "a" || rows[1].Name != "b" || rows[2].Name != "d" {
		t.Errorf("the actions are %+v, %v", rows, err)
	}
}
