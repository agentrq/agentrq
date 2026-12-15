// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/config"
	"gorm.io/gorm"
)

// These tests run several instances on one Postgres database, which
// AGENTRQ_TEST_POSTGRES_DSN names; without it they are skipped.

// listeners counts the notification listeners connected to db.
func listeners(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name LIKE 'agentrq-listener %'").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func noticeTable(t *testing.T, db *gorm.DB) bool {
	t.Helper()
	var exists bool
	if err := db.Raw("SELECT to_regclass('cluster_notices') IS NOT NULL").Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	return exists
}

// onPostgres runs a test app on the fresh database dsn names, with the
// blocks in overlay.
func onPostgres(t *testing.T, dsn string, overlay map[string][]byte) func(*Config) {
	return func(cfg *Config) {
		blocks := maps.Clone(overlay)
		blocks["postgres"] = []byte(`{"enabled":true,"dsn":"` + dsn + `"}`)
		svc, err := config.Overlay(cfg.ConfigSvc, blocks)
		if err != nil {
			t.Fatal(err)
		}
		db, err := openMigratedDatabase(svc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		cfg.ConfigSvc, cfg.DB = svc, db
	}
}

// With cluster mode off, an app on Postgres opens no listener connection,
// makes no notice table and holds no node lease: its node is configured or
// derived, as ever.
func TestPGClusterModeOffListensToNothing(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a := newTestApp(t, onPostgres(t, dsn, map[string][]byte{}))
	if a.cluster != nil || a.bus.Forwarding() || a.lease != nil {
		t.Fatal("cluster mode off built the cluster node")
	}
	time.Sleep(300 * time.Millisecond)
	if n := listeners(t, db); n != 0 || noticeTable(t, db) || leaseTableExists(t, db) {
		t.Errorf("%d listeners, notice table %v, lease table %v", n, noticeTable(t, db), leaseTableExists(t, db))
	}
}

// In cluster mode, the app's listener connects on a connection of its own
// and makes the notice table; shutdown closes it.
func TestPGClusterModeOnListens(t *testing.T) {
	dsn := freshPostgres(t)
	db := openPostgres(t, dsn)
	a, err := New(testConfig(t, onPostgres(t, dsn, clusterReady), func(cfg *Config) {
		cfg.Idgen.Node = 7
		cfg.Network.TrustedProxies = "127.0.0.1"
		cfg.Prometheus = PrometheusConfig{Enabled: true, Token: testMetricsToken}
		cfg.Cluster = clusterBlock("127.0.0.1:0")
	}))
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the listener", func() bool { return clusterMetric(a, "agentrq_cluster_notify_listening") == 1 })
	if n := listeners(t, db); n != 1 || !noticeTable(t, db) {
		t.Errorf("%d listeners, notice table %v", n, noticeTable(t, db))
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the listener to close", func() bool { return listeners(t, db) == 0 })
}
