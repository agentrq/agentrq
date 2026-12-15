// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/clusterconnections"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// clusterNodeOn starts an instance in cluster mode named instanceID, on db
// when it is given, else on a database of its own, and stops it when the
// test ends unless the test already did.
func clusterNodeOn(t *testing.T, instanceID string, db dbconn.DBConn) *App {
	t.Helper()
	a, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0"), func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Cluster.InstanceID = instanceID
		// Each leases its node number: one set would be the same on both.
		cfg.Idgen.Node = 0
		if db != nil {
			cfg.DB = db
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	return a
}

// Two instances on one database, on each database the tests have: admin
// stats on either sum both counts; a count older than 45 s is listed as
// missing, the sum partial; an instance that shuts down deletes its own
// count only, and is then neither counted nor missing.
func TestClusterStreamCountsAcrossInstances(t *testing.T) {
	for name, setDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setDB(t)
			db := clusterDB(t)
			a := clusterNodeOn(t, "agentrq-0", db)
			b := clusterNodeOn(t, "agentrq-1", db)
			conn := db.Conn(context.Background())

			// Each wrote its count as it started.
			for _, node := range []*App{a, b} {
				if got, want := adminStats(t, node), `{"mcpConnections":0,"machines":0,"users":[],`+
					`"cluster":{"instances":["agentrq-0","agentrq-1"],"missing":[],"partial":false}}`; got != want {
					t.Errorf("admin stats = %s, want %s", got, want)
				}
			}

			// The streams each holds, as its next write would put them.
			now := time.Now()
			for _, row := range []model.ClusterStreamCount{
				{InstanceID: "agentrq-0", ByAccount: `{"` + testClusterAccount + `":1,"7":2}`, UpdatedAt: now},
				{InstanceID: "agentrq-1", ByAccount: `{"` + testClusterAccount + `":3}`, UpdatedAt: now},
			} {
				if err := conn.Save(&row).Error; err != nil {
					t.Fatal(err)
				}
			}
			if got, want := adminStats(t, a), `{"mcpConnections":6,"machines":0,"users":[`+
				`{"userId":"0Zdhll2UkRl","mcpConnections":4,"machines":0},{"userId":"00000000007","mcpConnections":2,"machines":0}],`+
				`"cluster":{"instances":["agentrq-0","agentrq-1"],"missing":[],"partial":false}}`; got != want {
				t.Errorf("summed = %s, want %s", got, want)
			}

			// agentrq-1 last wrote 46 s ago.
			if err := conn.Model(&model.ClusterStreamCount{}).Where("instance_id = ?", "agentrq-1").
				Update("updated_at", now.Add(-46*time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			if got, want := adminStats(t, a), `{"mcpConnections":3,"machines":0,"users":[`+
				`{"userId":"00000000007","mcpConnections":2,"machines":0},{"userId":"0Zdhll2UkRl","mcpConnections":1,"machines":0}],`+
				`"cluster":{"instances":["agentrq-0"],"missing":["agentrq-1"],"partial":true}}`; got != want {
				t.Errorf("one stale = %s, want %s", got, want)
			}

			if err := b.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			var left []string
			if err := conn.Model(&model.ClusterStreamCount{}).Order("instance_id").Pluck("instance_id", &left).Error; err != nil || strings.Join(left, ",") != "agentrq-0" {
				t.Fatalf("rows after agentrq-1 shut down = %v, %v", left, err)
			}
			if got, want := adminStats(t, a), `{"mcpConnections":3,"machines":0,"users":[`+
				`{"userId":"00000000007","mcpConnections":2,"machines":0},{"userId":"0Zdhll2UkRl","mcpConnections":1,"machines":0}],`+
				`"cluster":{"instances":["agentrq-0"],"missing":[],"partial":false}}`; got != want {
				t.Errorf("after the shutdown = %s, want %s", got, want)
			}
			if got := streamCountMetric(b, "delete", "ok"); got != 1 {
				t.Errorf("deletes counted = %v", got)
			}
		})
	}
}

// clusterDB is the database the env names, migrated, as both instances of
// a test share it.
func clusterDB(t *testing.T) dbconn.DBConn {
	t.Helper()
	db, err := openMigratedDatabase(testConfig(t).ConfigSvc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	return db
}

// A database that refuses the counts is counted, and never stops anything:
// the writes go on failing, admin stats answer with this instance's own
// count, marked partial, and shutdown still ends cleanly.
func TestClusterStreamCountFailuresAreCounted(t *testing.T) {
	streamCountEvery = 10 * time.Millisecond
	t.Cleanup(func() { streamCountEvery = clusterconnections.WriteEvery })
	for name, setDB := range configDatabases(t) {
		t.Run(name, func(t *testing.T) {
			setDB(t)
			db := clusterDB(t)
			a := clusterNodeOn(t, "agentrq-0", db)
			if err := db.Conn(context.Background()).Migrator().DropTable(&model.ClusterStreamCount{}); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for streamCountMetric(a, "write", "error") < 2 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if got := streamCountMetric(a, "write", "error"); got < 2 {
				t.Fatalf("failed writes counted = %v, want the ticks to go on", got)
			}
			if got, want := adminStats(t, a), `{"mcpConnections":0,"machines":0,"users":[],`+
				`"cluster":{"instances":["agentrq-0"],"missing":[],"partial":true}}`; got != want {
				t.Errorf("admin stats = %s, want %s", got, want)
			}
			if got := streamCountMetric(a, "read", "error"); got != 1 {
				t.Errorf("failed reads counted = %v", got)
			}
			if err := a.Shutdown(context.Background()); err != nil {
				t.Fatalf("shutdown = %v", err)
			}
			if got := streamCountMetric(a, "delete", "error"); got != 1 {
				t.Errorf("failed deletes counted = %v", got)
			}
		})
	}
}

// A table cluster mode cannot create stops the start, naming it.
func TestAClusterTableThatCannotBeMadeStopsTheStart(t *testing.T) {
	db := clusterDB(t)
	if err := db.Conn(context.Background()).Exec("CREATE VIEW cluster_stream_counts AS SELECT 1 AS instance_id").Error; err != nil {
		t.Fatal(err)
	}
	_, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0"), func(cfg *Config) { cfg.DB = db }))
	if err == nil || !strings.HasPrefix(err.Error(), "migrate cluster tables: ") {
		t.Errorf("err = %v", err)
	}
}

// streamCountMetric is agentrq_cluster_stream_counts_total for op and
// result on a.
func streamCountMetric(a *App, op, result string) float64 {
	return clusterMetric(a, "agentrq_cluster_stream_counts_total", `op="`+op+`"`, `result="`+result+`"`)
}
