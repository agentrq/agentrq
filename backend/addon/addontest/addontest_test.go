// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addontest

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The server's own tables are made, as an add-on's tests read them, and no
// add-on's.
func TestMigrate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	if db.Migrator().HasTable("users") {
		t.Error("made a users table, which no server makes")
	}
	for _, table := range []string{"tasks", "event_triggers"} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("no %s table", table)
		}
	}
	tables, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if strings.HasPrefix(table, "addon_") {
			t.Errorf("%s is an add-on's table", table)
		}
	}
	if !db.Migrator().HasColumn("event_triggers", "target_kind") {
		t.Error("event_triggers has no target_kind")
	}
}
