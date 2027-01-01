// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	configmocks "github.com/agentrq/agentrq/backend/internal/service/mocks/config"
	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"gorm.io/gorm"
)

func mockConfig(t *testing.T, cfg postgresConfig, err error) *configmocks.MockService {
	t.Helper()
	m := configmocks.NewMockService(gomock.NewController(t))
	m.EXPECT().Populate("postgres", gomock.Any()).DoAndReturn(func(_ string, v any) error {
		*v.(*postgresConfig) = cfg
		return err
	})
	return m
}

// fakeDB stands in for the server: it refuses the first failures attempts,
// then opens an in-memory database. It records every wait between attempts.
func fakeDB(t *testing.T, failures int) (attempts *int, waits *[]time.Duration) {
	t.Helper()
	attempts, waits = new(int), new([]time.Duration)
	oldOpen, oldSleep := openDB, sleep
	t.Cleanup(func() { openDB, sleep = oldOpen, oldSleep })
	openDB = func(dsn string) (*gorm.DB, error) {
		*attempts++
		if *attempts <= failures {
			return nil, errors.New("dial tcp: connection refused")
		}
		return gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	}
	sleep = func(d time.Duration) { *waits = append(*waits, d) }
	return attempts, waits
}

func TestNewIsDisabled(t *testing.T) {
	attempts, _ := fakeDB(t, 0)
	_, err := New(Params{Config: mockConfig(t, postgresConfig{}, nil)})
	if !errors.Is(err, ErrDisabled) {
		t.Errorf("got %v, want ErrDisabled", err)
	}
	if *attempts != 0 {
		t.Error("a disabled database was connected to")
	}
}

func TestNewConfigError(t *testing.T) {
	_, err := New(Params{Config: mockConfig(t, postgresConfig{}, errors.New("postgres section is not valid yaml"))})
	if err == nil || errors.Is(err, ErrDisabled) {
		t.Errorf("got %v, want the config error", err)
	}
}

// A database that is still starting is waited for, with growing waits.
func TestNewRetriesUntilTheDatabaseAnswers(t *testing.T) {
	attempts, waits := fakeDB(t, 3)
	repo, err := New(Params{Config: mockConfig(t, postgresConfig{Enabled: true, DSN: "host=db", MaxIdleConns: "2", MaxOpenConns: "4", MaxConnLifetime: time.Minute}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close(context.Background())
	if *attempts != 4 {
		t.Errorf("connected on attempt %d, want 4", *attempts)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !slices.Equal(*waits, want) {
		t.Errorf("waited %v, want %v", *waits, want)
	}
	if repo.Conn(context.Background()) == nil {
		t.Error("no connection")
	}
}

// An enabled database that never answers is an error, after every attempt.
func TestNewGivesUpAfterEveryAttempt(t *testing.T) {
	attempts, waits := fakeDB(t, connectAttempts)
	_, err := New(Params{Config: mockConfig(t, postgresConfig{Enabled: true, DSN: "host=db"}, nil)})
	if err == nil || errors.Is(err, ErrDisabled) || !strings.Contains(err.Error(), "failed to connect after 8 attempts: dial tcp: connection refused") {
		t.Fatalf("got %v", err)
	}
	if *attempts != connectAttempts {
		t.Errorf("tried %d times, want %d", *attempts, connectAttempts)
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(*waits, want) {
		t.Errorf("waited %v, want %v", *waits, want)
	}
}

// The real opener reaches the server at once, so a closed port fails fast.
func TestOpenDBReportsAnUnreachableServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if _, err := openDB(fmt.Sprintf("host=127.0.0.1 port=%d user=u dbname=d sslmode=disable connect_timeout=2", port)); err == nil {
		t.Error("a closed port opened")
	}
}

// A server that accepts a connection and never answers, as a database just
// failed over can, is given up on: after the DSN's connect_timeout, or ours.
func TestOpenDBGivesUpOnASilentServer(t *testing.T) {
	// Never accepted: the kernel completes the handshake, and nothing answers.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	t.Setenv("PGCONNECT_TIMEOUT", "")
	dsn := fmt.Sprintf("host=127.0.0.1 port=%d user=u dbname=d sslmode=disable", ln.Addr().(*net.TCPAddr).Port)
	old := connectTimeout
	t.Cleanup(func() { connectTimeout = old })
	for name, c := range map[string]struct {
		dsn  string
		ours time.Duration
	}{
		"ours":          {dsn, 100 * time.Millisecond},
		"the DSN's own": {dsn + " connect_timeout=1", time.Hour},
	} {
		connectTimeout = c.ours
		done := make(chan error, 1)
		go func() {
			_, err := openDB(c.dsn)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: a silent server opened", name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: still waiting", name)
		}
	}
}

// A DSN the driver cannot read stops startup at once, without retrying.
func TestNewRefusesAnUnreadableDSN(t *testing.T) {
	for name, dsn := range map[string]string{
		"unknown sslmode":     "host=db sslmode=always",
		"missing sslrootcert": "host=db sslmode=verify-full sslrootcert='/no/such/ca.pem'",
	} {
		t.Run(name, func(t *testing.T) {
			attempts, waits := fakeDB(t, 0)
			_, err := New(Params{Config: mockConfig(t, postgresConfig{Enabled: true, DSN: dsn}, nil)})
			if err == nil || !strings.Contains(err.Error(), "postgres.dsn: ") {
				t.Fatalf("got %v, want a postgres.dsn error", err)
			}
			if *attempts != 0 || len(*waits) != 0 {
				t.Errorf("connected %d times, waited %v", *attempts, *waits)
			}
		})
	}
}
