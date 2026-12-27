// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPoolSize(t *testing.T) {
	for _, c := range []struct {
		name               string
		open, idle         string
		wantOpen, wantIdle int
		want               error
		says               string
	}{
		{name: "unset keeps today's numbers", wantOpen: 100, wantIdle: 10},
		{name: "both set", open: "15", idle: "3", wantOpen: 15, wantIdle: 3},
		{name: "a small pool shrinks the idle default", open: "5", wantOpen: 5, wantIdle: 5},
		{name: "the smallest pool", open: "2", wantOpen: 2, wantIdle: 2},
		{name: "no idle connections", idle: "0", wantOpen: 100, wantIdle: 0},
		{name: "as many idle as open", open: "20", idle: "20", wantOpen: 20, wantIdle: 20},
		{name: "open not a number", open: "many", want: ErrPoolNotANumber, says: `AGENTRQ_POSTGRES_MAX_OPEN_CONNS is "many"`},
		{name: "idle not a number", idle: "2.5", want: ErrPoolNotANumber, says: `AGENTRQ_POSTGRES_MAX_IDLE_CONNS is "2.5"`},
		{name: "one connection", open: "1", want: ErrPoolTooSmall, says: "AGENTRQ_POSTGRES_MAX_OPEN_CONNS is 1, and the smallest is 2"},
		// database/sql reads 0 as no limit at all.
		{name: "no connection", open: "0", want: ErrPoolTooSmall},
		{name: "negative open", open: "-5", want: ErrPoolTooSmall},
		{name: "negative idle", idle: "-1", want: ErrPoolIdleNegative, says: "AGENTRQ_POSTGRES_MAX_IDLE_CONNS is -1"},
		{name: "idle above open", open: "5", idle: "6", want: ErrPoolIdleAboveOpen, says: "AGENTRQ_POSTGRES_MAX_IDLE_CONNS is 6, and AGENTRQ_POSTGRES_MAX_OPEN_CONNS is 5"},
		{name: "idle above the default open", idle: "101", want: ErrPoolIdleAboveOpen},
	} {
		t.Run(c.name, func(t *testing.T) {
			open, idle, err := poolSize(postgresConfig{MaxOpenConns: c.open, MaxIdleConns: c.idle})
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if err != nil && !strings.Contains(err.Error(), c.says) {
				t.Errorf("error %q does not say %q", err, c.says)
			}
			if open != c.wantOpen || idle != c.wantIdle {
				t.Errorf("open %d, idle %d; want %d and %d", open, idle, c.wantOpen, c.wantIdle)
			}
		})
	}
}

func TestNewSizesThePool(t *testing.T) {
	fakeDB(t, 0)
	repo, err := New(Params{Config: mockConfig(t, postgresConfig{Enabled: true, DSN: "host=db", MaxOpenConns: "5", MaxIdleConns: "3"}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close(context.Background())
	db, err := repo.Conn(context.Background()).DB()
	if err != nil {
		t.Fatal(err)
	}
	// Five taken at once and handed back: three stay.
	var closers []func() error
	for range 5 {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		closers = append(closers, conn.Close)
	}
	for _, done := range closers {
		if err := done(); err != nil {
			t.Fatal(err)
		}
	}
	if s := db.Stats(); s.MaxOpenConnections != 5 || s.Idle != 3 {
		t.Errorf("may open %d and keeps %d, want 5 and 3", s.MaxOpenConnections, s.Idle)
	}
}

// A wrong size stops the start before anything is dialed.
func TestNewRefusesAWrongPoolSize(t *testing.T) {
	attempts, _ := fakeDB(t, 0)
	_, err := New(Params{Config: mockConfig(t, postgresConfig{Enabled: true, DSN: "host=db", MaxOpenConns: "1"}, nil)})
	if !errors.Is(err, ErrPoolTooSmall) {
		t.Errorf("got %v, want ErrPoolTooSmall", err)
	}
	if *attempts != 0 {
		t.Error("the database was connected to")
	}
}
