// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/localstatus"
)

// stubServe replaces the serve that follows an enrolment and counts the calls.
func stubServe(t *testing.T) *int {
	t.Helper()
	calls := 0
	previous := serveEnrolled
	t.Cleanup(func() { serveEnrolled = previous })
	serveEnrolled = func(_ context.Context, args []string) error {
		calls++
		if len(args) != 0 {
			t.Errorf("serve args = %q; want none, as a plain `agentrqd serve`", args)
		}
		return nil
	}
	return &calls
}

// A first enrolment is one command: it connects without being asked to.
func TestEnrolThenServes(t *testing.T) {
	calls := stubServe(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"machineId":"m1","userId":"u1","machineToken":"t1"}`))
	}))
	defer srv.Close()

	if err := cmdEnrol(context.Background(), []string{"--server", srv.URL, "--code", "ABCD"}); err != nil {
		t.Fatalf("enrol: %v", err)
	}
	if *calls != 1 {
		t.Errorf("serve ran %d times after enrolling; want 1", *calls)
	}
}

// The package indexes an enrolment was given reach the serve it starts, which
// has no arguments, through the environment; a bad one stops it before it
// enrols.
func TestEnrolHandsTheIndexesToServe(t *testing.T) {
	calls := stubServe(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("npm_config_registry", "")
	t.Setenv("UV_DEFAULT_INDEX", "")
	t.Setenv("UV_INDEX_URL", "")
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		_, _ = w.Write([]byte(`{"machineId":"m1","userId":"u1","machineToken":"t1"}`))
	}))
	defer srv.Close()

	if err := cmdEnrol(context.Background(), []string{"--server", srv.URL, "--code", "ABCD", "--pypi-index", "ftp://x"}); err == nil || asked != 0 {
		t.Errorf("a bad --pypi-index: %v, the server asked %d times; want refused first", err, asked)
	}
	const npm, pypi = "https://artifactory.example.com/api/npm/npm/", "https://artifactory.example.com/api/pypi/pypi/simple"
	if err := cmdEnrol(context.Background(), []string{"--server", srv.URL, "--code", "ABCD", "--npm-registry", npm, "--pypi-index", pypi}); err != nil {
		t.Fatalf("enrol: %v", err)
	}
	if *calls != 1 || os.Getenv("npm_config_registry") != npm || os.Getenv("UV_DEFAULT_INDEX") != pypi {
		t.Errorf("serve ran %d times with npm %q, uv %q; want once, with both", *calls, os.Getenv("npm_config_registry"), os.Getenv("UV_DEFAULT_INDEX"))
	}
}

func TestServeAfterEnrol(t *testing.T) {
	t.Run("serves when nothing is running", func(t *testing.T) {
		calls := stubServe(t)
		if err := serveAfterEnrol(context.Background(), t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		if *calls != 1 {
			t.Errorf("serve ran %d times; want 1", *calls)
		}
	})

	// A second daemon would open a second connection with the same token.
	t.Run("leaves a running daemon alone", func(t *testing.T) {
		calls := stubServe(t)
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: 4242}); err != nil {
			t.Fatal(err)
		}
		if err := serveAfterEnrol(context.Background(), dir, time.Now()); err != nil {
			t.Fatal(err)
		}
		if *calls != 0 {
			t.Errorf("serve ran %d times beside a running daemon; want 0", *calls)
		}
	})

	// A killed daemon leaves its report behind; that is not one running.
	t.Run("serves past a stale report", func(t *testing.T) {
		calls := stubServe(t)
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: 4242}); err != nil {
			t.Fatal(err)
		}
		if err := serveAfterEnrol(context.Background(), dir, time.Now().Add(localstatus.Stale+time.Minute)); err != nil {
			t.Fatal(err)
		}
		if *calls != 1 {
			t.Errorf("serve ran %d times; want 1", *calls)
		}
	})
}
