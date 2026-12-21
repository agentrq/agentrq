// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

func clusterDB(t *testing.T) dbconn.DBConn {
	t.Helper()
	db, err := openMigratedDatabase(testConfig(t).ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	return db
}

// A read-only database must stop startup when cluster mode needs a new table.
func TestAClusterTableThatCannotBeMadeStopsTheStart(t *testing.T) {
	db := clusterDB(t)
	if err := db.Conn(context.Background()).Exec("PRAGMA query_only = ON").Error; err != nil {
		t.Fatal(err)
	}
	_, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0"), func(cfg *Config) { cfg.DB = db }))
	if err == nil || !strings.HasPrefix(err.Error(), "migrate cluster tables: ") {
		t.Errorf("err = %v", err)
	}
}
