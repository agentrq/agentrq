// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"net"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// asideSpy counts the uses of a pool cluster mode's liveness is given.
type asideSpy struct {
	dbconn.DBConn
	used   int
	closed bool
}

func (s *asideSpy) Conn(ctx context.Context) *gorm.DB { s.used++; return s.DBConn.Conn(ctx) }
func (s *asideSpy) Close(context.Context)             { s.closed = true }

// spyOnAsides stands in for the second pools, by their size. A size in fails
// is refused.
func spyOnAsides(t *testing.T, fails ...int) map[int]*asideSpy {
	t.Helper()
	spies := map[int]*asideSpy{}
	old := asideOf
	t.Cleanup(func() { asideOf = old })
	asideOf = func(db dbconn.DBConn, conns int) (dbconn.DBConn, error) {
		if slices.Contains(fails, conns) {
			return nil, errFlaky
		}
		spies[conns] = &asideSpy{DBConn: db}
		return spies[conns], nil
	}
	return spies
}

// The node lease and the member list are given a pool of their own, the
// heartbeat another, and both are closed with the app.
func TestClusterModeReachesTheDatabaseAside(t *testing.T) {
	spies := spyOnAsides(t)
	a, err := New(testConfig(t, clusterOn(t, freeAddr(t))))
	if err != nil {
		t.Fatal(err)
	}
	rest, beats := spies[clusterConns], spies[clusterBeatConns]
	if len(spies) != 2 || rest == nil || beats == nil {
		t.Fatalf("pools of %v", slices.Collect(maps.Keys(spies)))
	}
	if rest.used != 2 {
		t.Errorf("the pool was used %d times, want by the lease and the member list", rest.used)
	}
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !rest.closed || !beats.closed {
		t.Error("a second pool was left open")
	}
}

// Off, no second pool is asked for.
func TestClusterModeOffOpensNoSecondPool(t *testing.T) {
	spies := spyOnAsides(t)
	if a := newTestApp(t); a.liveness != nil || a.beats != nil || len(spies) != 0 {
		t.Error("a second pool was opened with cluster mode off")
	}
}

func TestClusterModeAsideFailures(t *testing.T) {
	spyOnAsides(t, clusterConns)
	if _, err := New(testConfig(t, clusterOn(t, freeAddr(t)))); !errors.Is(err, errFlaky) {
		t.Errorf("New = %v, want the second pool's error", err)
	}
	spies := spyOnAsides(t, clusterBeatConns)
	if _, err := New(testConfig(t, clusterOn(t, freeAddr(t)))); !errors.Is(err, errFlaky) || !spies[clusterConns].closed {
		t.Errorf("New = %v, want the heartbeat pool's error and the other closed", err)
	}

	// A start that fails later closes both.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	spies = spyOnAsides(t)
	_, err = New(testConfig(t, clusterOn(t, taken.Addr().String())))
	if err == nil || !spies[clusterConns].closed || !spies[clusterBeatConns].closed {
		t.Errorf("New = %v, want both pools closed", err)
	}
}

// With every connection of the server's pool busy, the beats go on and the
// node lease is renewed: the instance stays in the live list. The beats go on
// with the other liveness connections busy as well, as behind slow reads.
func TestPGClusterLivenessNeedsNoConnectionOfTheServersPool(t *testing.T) {
	dsn := freshPostgres(t)
	observer := openPostgres(t, dsn)
	var pool *sql.DB
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) {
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
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("beat %v to %v, lease %v to %v", firstBeat.Time, beat.Time, firstLease.Time, lease.Time)
		}
	}

	// Now every other liveness connection too: the members lock holds one.
	rest, err := a.liveness.Conn(ctx).DB()
	if err != nil {
		t.Fatal(err)
	}
	for range clusterConns - 1 {
		busy, err := rest.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = busy.Close() })
	}
	since, _ := seen()
	// Longer than the 3 s after which an instance without a beat fences.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		beat, _ := seen()
		if beat.Time.Sub(since.Time) > 4*time.Second {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("beats stopped: %v to %v", since.Time, beat.Time)
		}
	}
}
