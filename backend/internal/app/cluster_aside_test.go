// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// asideSpy counts the uses of the pool cluster mode's liveness is given.
type asideSpy struct {
	dbconn.DBConn
	used   int
	closed bool
}

func (s *asideSpy) Conn(ctx context.Context) *gorm.DB { s.used++; return s.DBConn.Conn(ctx) }
func (s *asideSpy) Close(context.Context)             { s.closed = true }

func spyOnAside(t *testing.T, err error) *asideSpy {
	t.Helper()
	spy := &asideSpy{}
	old := asideOf
	t.Cleanup(func() { asideOf = old })
	asideOf = func(db dbconn.DBConn, conns int) (dbconn.DBConn, error) {
		if conns != clusterConns {
			t.Errorf("a pool of %d, want %d", conns, clusterConns)
		}
		spy.DBConn = db
		return spy, err
	}
	return spy
}

// The node lease and the member list are each given the pool of their own,
// which is closed with the app.
func TestClusterModeReachesTheDatabaseAside(t *testing.T) {
	spy := spyOnAside(t, nil)
	a, err := New(testConfig(t, clusterOn(t, freeAddr(t))))
	if err != nil {
		t.Fatal(err)
	}
	if spy.used != 2 {
		t.Errorf("the aside pool was used %d times, want by the lease and the member list", spy.used)
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !spy.closed {
		t.Error("the aside pool was left open")
	}
}

// Off, no second pool is asked for.
func TestClusterModeOffOpensNoSecondPool(t *testing.T) {
	spy := spyOnAside(t, nil)
	if a := newTestApp(t); a.liveness != nil || spy.DBConn != nil {
		t.Error("a second pool was opened with cluster mode off")
	}
}

func TestClusterModeAsideFailures(t *testing.T) {
	spyOnAside(t, errFlaky)
	if _, err := New(testConfig(t, clusterOn(t, freeAddr(t)))); !errors.Is(err, errFlaky) {
		t.Errorf("New = %v, want the second pool's error", err)
	}

	// A start that fails later closes it.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	spy := spyOnAside(t, nil)
	_, err = New(testConfig(t, clusterOn(t, taken.Addr().String())))
	if err == nil || !spy.closed {
		t.Errorf("New = %v, closed %v", err, spy.closed)
	}
}

// With every connection of the server's pool busy, the beats go on and the
// node lease is renewed: the instance stays in the live list.
func TestPGClusterLivenessNeedsNoConnectionOfTheServersPool(t *testing.T) {
	dsn := freshPostgres(t)
	observer := openPostgres(t, dsn)
	var pool *sql.DB
	newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) {
		var err error
		if pool, err = cfg.DB.Conn(context.Background()).DB(); err != nil {
			t.Fatal(err)
		}
	})
	// The whole pool is taken, as by requests that do not finish.
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	held, err := pool.Conn(ctx)
	if err != nil {
		t.Fatalf("something keeps a connection of the server's pool: %v", err)
	}
	// Given back before the app is shut down.
	t.Cleanup(func() { _ = held.Close() })

	seen := func() (beat, lease sql.NullTime) {
		row := observer.Raw(`SELECT (SELECT max(last_seen) FROM cluster_instances),
			(SELECT max(expires_at) FROM cluster_node_leases)`).Row()
		if err := row.Scan(&beat, &lease); err != nil {
			t.Fatal(err)
		}
		return beat, lease
	}
	var firstBeat, firstLease sql.NullTime
	// A beat every second, a renewal every three.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		beat, lease := seen()
		if !firstBeat.Valid {
			firstBeat, firstLease = beat, lease
		} else if beat.Time.After(firstBeat.Time) && lease.Time.After(firstLease.Time) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("beat %v to %v, lease %v to %v", firstBeat.Time, beat.Time, firstLease.Time, lease.Time)
		}
	}
}
