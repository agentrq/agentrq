// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/supervisor"
)

// enrolAs enrols profile "work" against srv,
// with serve stubbed out by the caller.
func enrolAs(t *testing.T, srv *httptest.Server) error {
	t.Helper()
	return cmdEnrol(context.Background(), []string{"--server", srv.URL, "--code", "ABCD", "--profile", "work"})
}

// saved writes what the machine page would have saved for "work".
func saved(t *testing.T, state string) []string {
	t.Helper()
	files := []string{filepath.Join(state, "agents", "work.json"), filepath.Join(state, "gateway", "work.json")}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func exist(files []string) (n int) {
	for _, f := range files {
		if _, err := os.Stat(f); err == nil {
			n++
		}
	}
	return n
}

// A profile id taken by another account, on this server or another, starts
// with none of what the last account saved on the machine page; the same
// account re-enrolling keeps it.
func TestEnrolForgetsAnotherAccountsSettings(t *testing.T) {
	clearProxyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Cleanup(func() { supervisor.SetCustomAgentsDir(""); supervisor.SetGatewayDir("") })
	previous := serveEnrolled
	t.Cleanup(func() { serveEnrolled = previous })
	serveEnrolled = func(context.Context, []string) error { return nil }

	user := "u1"
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"machineId":"m1","userId":"` + user + `","machineToken":"t1"}`))
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	if err := enrolAs(t, srv); err != nil {
		t.Fatal(err)
	}
	st, err := stores()
	if err != nil {
		t.Fatal(err)
	}

	files := saved(t, st.dir)
	if err := enrolAs(t, srv); err != nil {
		t.Fatal(err)
	}
	if exist(files) != 2 {
		t.Error("the same account re-enrolling lost its settings")
	}

	user = "u2"
	if err := enrolAs(t, srv); err != nil {
		t.Fatal(err)
	}
	if exist(files) != 0 {
		t.Error("another account kept the last one's settings")
	}

	files = saved(t, st.dir)
	other := httptest.NewServer(handler)
	defer other.Close()
	if err := enrolAs(t, other); err != nil {
		t.Fatal(err)
	}
	if exist(files) != 0 {
		t.Error("the same user id on another server kept the settings")
	}
}

// A profile id never enrolled here, but with files left from before, starts
// clean; and settings that cannot be removed stop the enrolment.
func TestEnrolOfANewProfileClearsLeftovers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX folder modes")
	}
	clearProxyEnv(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Cleanup(func() { supervisor.SetCustomAgentsDir(""); supervisor.SetGatewayDir("") })
	previous := serveEnrolled
	t.Cleanup(func() { serveEnrolled = previous })
	serveEnrolled = func(context.Context, []string) error { return nil }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"machineId":"m1","userId":"u1","machineToken":"t1"}`))
	}))
	defer srv.Close()

	st, err := stores()
	if err != nil {
		t.Fatal(err)
	}
	files := saved(t, st.dir)
	// A folder where a file should be cannot be removed as one.
	if err := os.Remove(files[1]); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(files[1], "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := enrolAs(t, srv); err == nil || !strings.Contains(err.Error(), "last account") {
		t.Fatalf("an unremovable setting: %v", err)
	}
	if err := os.RemoveAll(files[1]); err != nil {
		t.Fatal(err)
	}
	if err := enrolAs(t, srv); err != nil {
		t.Fatal(err)
	}
	if exist(files) != 0 {
		t.Error("a new profile kept leftover settings")
	}
}
