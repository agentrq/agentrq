// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package telemetry

import (
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

const (
	forkParent = int64(10)
	forkID     = int64(11)
	noFork     = int64(12)
	mergedFork = int64(13)
)

// storedAfter runs record on a controller, and answers how many rows each
// workspace has once it is closed.
func storedAfter(t *testing.T, db *gorm.DB, record func(c *controller)) map[int64]int {
	t.Helper()
	c := New(Params{DB: &memDBConn{db: db}}).(*controller)
	c.wg.Add(1)
	go c.worker()
	record(c)
	c.Close()
	var rows []model.Telemetry
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	byWorkspace := map[int64]int{}
	for _, r := range rows {
		byWorkspace[r.WorkspaceID]++
	}
	return byWorkspace
}

func forkTelemetryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := openMemDB(t, &model.Workspace{}, &model.Telemetry{}, &model.MCPClient{})
	if err := db.Create(&[]model.Workspace{
		{ID: forkParent, Name: "app"}, {ID: forkID, Name: "app-fork", ForkOfID: forkParent}, {ID: noFork, Name: "other"},
	}).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func wantRows(t *testing.T, got, want map[int64]int) {
	t.Helper()
	for _, id := range []int64{0, forkParent, forkID, noFork, mergedFork} {
		if got[id] != want[id] {
			t.Errorf("workspace %d has %d rows, want %d", id, got[id], want[id])
		}
	}
}

// What happens in a fork is its parent's, whoever tells of it: the server, a
// browser, an add-on or an agent's MCP call. The forks are read once for all
// that is written together, not once an event.
func TestAForksEventsAreItsParents(t *testing.T) {
	db := forkTelemetryDB(t)
	reads := 0
	if err := db.Callback().Query().Before("gorm:query").Register("count", func(tx *gorm.DB) {
		if tx.Statement.Table == "workspaces" {
			reads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	got := storedAfter(t, db, func(c *controller) {
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskComplete, UserID: 1, WorkspaceID: forkID})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionUICopyLink, UserID: 1, WorkspaceID: forkID})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionAddOn, UserID: 1, WorkspaceID: forkID})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskFromScheduled, UserID: 1, WorkspaceID: forkID}) // two rows
		c.recordMCP(mcp.MCPEvent{Action: mcp.ActionMCPToolCall, ToolName: "task", UserID: 1, WorkspaceID: forkID})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskComplete, UserID: 1, WorkspaceID: forkParent})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskComplete, UserID: 1, WorkspaceID: noFork})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionMachineAdd, UserID: 1}) // of no workspace
	})
	wantRows(t, got, map[int64]int{0: 1, forkParent: 7, noFork: 1})
	if reads != 1 {
		t.Errorf("the workspaces were read %d times, want once", reads)
	}
}

// A task finished in a fork just before it is merged is written after the fork
// is gone, and still counts for the parent.
func TestAMergedForksLastEventsAreItsParents(t *testing.T) {
	got := storedAfter(t, forkTelemetryDB(t), func(c *controller) {
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskComplete, UserID: 1, WorkspaceID: mergedFork})
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionWorkspaceForkMerge, UserID: 1, WorkspaceID: forkParent, ResourceID: mergedFork})
	})
	wantRows(t, got, map[int64]int{forkParent: 2})
}

// With the forks unread nothing is lost: the rows stay the fork's, until the
// next start moves them.
func TestEventsAreStoredWithTheForksUnread(t *testing.T) {
	db := forkTelemetryDB(t)
	if err := db.Callback().Query().Before("gorm:query").Register("fail", func(tx *gorm.DB) {
		if tx.Statement.Table == "workspaces" {
			_ = tx.AddError(errors.New("database unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	got := storedAfter(t, db, func(c *controller) {
		c.recordCRUD(entity.CRUDEvent{Action: entity.ActionTaskComplete, UserID: 1, WorkspaceID: forkID})
	})
	wantRows(t, got, map[int64]int{forkID: 1})
}
