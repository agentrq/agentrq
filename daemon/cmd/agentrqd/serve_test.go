// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/config"
	"github.com/agentrq/agentrq/daemon/internal/localstatus"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
)

// The precedence, decided once: the server's limit > --max-per-profile >
// AGENTRQD_MAX_PER_PROFILE > 8. A flag counts only when it is given. The
// machine cap is --max-per-machine > AGENTRQD_MAX_PER_MACHINE > automatic,
// the largest per-profile cap in force and never below 16.
func TestSessionCapsPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		env     map[string]string
		server  []int // limits the server sent, in order; nil is none yet
		profile supervisor.Cap
		machine supervisor.Cap
	}{
		{name: "the default alone", profile: supervisor.Cap{Limit: 8, From: "default"}, machine: supervisor.Cap{Limit: 16, From: "auto"}},
		{name: "the variable over the default", env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "12"},
			profile: supervisor.Cap{Limit: 12, From: "env"}, machine: supervisor.Cap{Limit: 16, From: "auto"}},
		{name: "the flag over the variable", args: []string{"--max-per-profile", "5"}, env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "12"},
			profile: supervisor.Cap{Limit: 5, From: "flag"}, machine: supervisor.Cap{Limit: 16, From: "auto"}},
		{name: "a flag given as 8, the default, still beats the variable", args: []string{"--max-per-profile", "8"}, env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "12"},
			profile: supervisor.Cap{Limit: 8, From: "flag"}, machine: supervisor.Cap{Limit: 16, From: "auto"}},
		{name: "nothing sent yet, or an old server that never sends: the flag", args: []string{"--max-per-profile", "30"},
			profile: supervisor.Cap{Limit: 30, From: "flag"}, machine: supervisor.Cap{Limit: 30, From: "auto"}},
		{name: "the server's limit over a lower flag", args: []string{"--max-per-profile", "4"}, server: []int{24},
			profile: supervisor.Cap{Limit: 24, From: "server"}, machine: supervisor.Cap{Limit: 24, From: "auto"}},
		{name: "the server's limit over a higher flag", args: []string{"--max-per-profile", "30"}, server: []int{24},
			profile: supervisor.Cap{Limit: 24, From: "server"}, machine: supervisor.Cap{Limit: 24, From: "auto"}},
		{name: "the server's limit over the variable", env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "2"}, server: []int{24},
			profile: supervisor.Cap{Limit: 24, From: "server"}, machine: supervisor.Cap{Limit: 24, From: "auto"}},
		{name: "the server's 0 is no cap, on the machine too", args: []string{"--max-per-profile", "4"}, server: []int{0},
			profile: supervisor.Cap{Limit: 0, From: "server"}, machine: supervisor.Cap{Limit: 0, From: "auto"}},
		{name: "a server limit changed while running", server: []int{24, 10},
			profile: supervisor.Cap{Limit: 10, From: "server"}, machine: supervisor.Cap{Limit: 16, From: "auto"}},
		{name: "an explicit machine cap holds a server limit above it", args: []string{"--max-per-machine", "16"}, server: []int{24},
			profile: supervisor.Cap{Limit: 24, From: "server"}, machine: supervisor.Cap{Limit: 16, From: "flag"}},
		{name: "the machine flag over its variable", args: []string{"--max-per-machine", "20"}, env: map[string]string{"AGENTRQD_MAX_PER_MACHINE": "40"},
			profile: supervisor.Cap{Limit: 8, From: "default"}, machine: supervisor.Cap{Limit: 20, From: "flag"}},
		{name: "the machine variable over automatic", env: map[string]string{"AGENTRQD_MAX_PER_MACHINE": "6"}, server: []int{24},
			profile: supervisor.Cap{Limit: 24, From: "server"}, machine: supervisor.Cap{Limit: 6, From: "env"}},
		{name: "a machine flag of 0 is no cap", args: []string{"--max-per-machine", "0"}, env: map[string]string{"AGENTRQD_MAX_PER_MACHINE": "6"},
			profile: supervisor.Cap{Limit: 8, From: "default"}, machine: supervisor.Cap{Limit: 0, From: "flag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := newFlags("serve")
			caps := capFlags(fs)
			if err := fs.Parse(tc.args); err != nil {
				t.Fatal(err)
			}
			got, err := caps(func(k string) string { return tc.env[k] })
			if err != nil {
				t.Fatalf("caps from %v and %v: %v", tc.args, tc.env, err)
			}
			got.Profiles = []string{"work"}
			sup := supervisor.NewWithCaps(nil, got)
			for _, n := range tc.server {
				sup.SetServerLimit("work", n)
			}
			profile, machine := sup.Caps("work")
			if profile != tc.profile || machine != tc.machine {
				t.Errorf("caps = %+v and machine %+v, want %+v and machine %+v", profile, machine, tc.profile, tc.machine)
			}
		})
	}
}

// A negative flag, or a variable that is not a whole number of 0 or more,
// refuses to start, naming what was wrong, rather than reading as unlimited
// or as the default.
func TestSessionCapsRefuseWhatTheyCannotRead(t *testing.T) {
	for _, tc := range []struct {
		args []string
		env  map[string]string
		want string
	}{
		{args: []string{"--max-per-profile", "-1"}, want: "--max-per-profile cannot be negative: -1"},
		{args: []string{"--max-per-machine", "-1"}, want: "--max-per-machine cannot be negative: -1"},
		{env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "-1"}, want: `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: "-1"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "ten"}, want: `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: "ten"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "+5"}, want: `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: "+5"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": " 5"}, want: `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: " 5"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_PROFILE": "2.5"}, want: `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: "2.5"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_MACHINE": "99999999999999999999"}, want: `AGENTRQD_MAX_PER_MACHINE must be a whole number, 0 or more: "99999999999999999999"`},
		{env: map[string]string{"AGENTRQD_MAX_PER_MACHINE": "-0"}, want: `AGENTRQD_MAX_PER_MACHINE must be a whole number, 0 or more: "-0"`},
	} {
		fs := newFlags("serve")
		caps := capFlags(fs)
		if err := fs.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if _, err := caps(func(k string) string { return tc.env[k] }); err == nil || err.Error() != tc.want {
			t.Errorf("caps from %v and %v: error %v, want %q", tc.args, tc.env, err, tc.want)
		}
	}
	// A bad variable refuses to start even beside the flag that wins over
	// it: strictly parsed, so it is found now and not when the flag goes.
	for _, tc := range []struct{ flag, env string }{
		{"--max-per-profile", "AGENTRQD_MAX_PER_PROFILE"},
		{"--max-per-machine", "AGENTRQD_MAX_PER_MACHINE"},
	} {
		fs := newFlags("serve")
		caps := capFlags(fs)
		_ = fs.Parse([]string{tc.flag, "3"})
		_, err := caps(func(k string) string {
			if k == tc.env {
				return "bad"
			}
			return ""
		})
		if want := tc.env + ` must be a whole number, 0 or more: "bad"`; err == nil || err.Error() != want {
			t.Errorf("%s 3 beside %s=bad: error %v, want %q", tc.flag, tc.env, err, want)
		}
	}
	if err := cmdServe(context.Background(), []string{"--max-per-profile", "-2"}); err == nil || !strings.Contains(err.Error(), "--max-per-profile") {
		t.Errorf("serve with a negative --max-per-profile: %v", err)
	}
	t.Setenv("AGENTRQD_MAX_PER_PROFILE", "lots")
	if err := cmdServe(context.Background(), nil); err == nil || !strings.Contains(err.Error(), `AGENTRQD_MAX_PER_PROFILE must be a whole number, 0 or more: "lots"`) {
		t.Errorf("serve with AGENTRQD_MAX_PER_PROFILE=lots: %v", err)
	}
}

// --forks-dir moves forks off the home folder's drive (#1444). Only an
// absolute path: a relative one would follow the folder the daemon started in.
func TestForksDir(t *testing.T) {
	if got, err := forksDir(""); err != nil || got != "" {
		t.Errorf("forksDir(\"\") = %q, %v; want the default", got, err)
	}
	abs := filepath.Join(t.TempDir(), "forks")
	if got, err := forksDir(abs + string(filepath.Separator) + "."); err != nil || got != abs {
		t.Errorf("forksDir(%q) = %q, %v; want %q", abs, got, err, abs)
	}
	if _, err := forksDir("forks"); err == nil {
		t.Error("a relative forks folder was accepted")
	}
	if err := cmdServe(context.Background(), []string{"--forks-dir", "forks"}); err == nil || !strings.Contains(err.Error(), "--forks-dir") {
		t.Errorf("serve with a relative --forks-dir: %v", err)
	}
}

// --acp-gateway runs a gateway already on the machine instead of npx, for a
// machine with no registry. It is kept in the environment, so the serve an
// enrolment starts runs it too, and serve refuses one it could not run.
func TestACPGateway(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	gw := filepath.Join(t.TempDir(), "acp-gateway")
	if err := os.WriteFile(gw, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	set := map[string]string{}
	setenv := func(k, v string) error { set[k] = v; return nil }
	if err := gatewayEnv("", setenv); err != nil || len(set) != 0 {
		t.Errorf("none = %v, set %v", err, set)
	}
	if err := gatewayEnv(gw, setenv); err != nil || set[envACPGateway] != gw {
		t.Errorf("given = %v, set %v", err, set)
	}
	if err := gatewayEnv("acp-gateway", setenv); err == nil || !strings.Contains(err.Error(), "--acp-gateway") {
		t.Errorf("a bare name: %v", err)
	}

	getenv := func(v string) func(string) string { return func(string) string { return v } }
	if err := useGateway(getenv("")); err != nil {
		t.Errorf("none: %v", err)
	}
	if err := useGateway(getenv(gw)); err != nil {
		t.Errorf("given: %v", err)
	}
	t.Cleanup(func() { supervisor.SetGatewayProgram("") })
	if err := useGateway(getenv(gw + "-missing")); err == nil || !strings.Contains(err.Error(), envACPGateway) {
		t.Errorf("a missing one: %v", err)
	}

	if err := cmdServe(context.Background(), []string{"--acp-gateway", "acp-gateway"}); err == nil || !strings.Contains(err.Error(), "--acp-gateway") {
		t.Errorf("serve with a bare --acp-gateway: %v", err)
	}
	// The variable a restart re-execs with is not a reason to stay offline:
	// serve says why and runs npx.
	var said strings.Builder
	applyGateway(getenv(gw+"-missing"), &said)
	if !strings.Contains(said.String(), envACPGateway) || !strings.Contains(said.String(), "with npx") {
		t.Errorf("a missing one said %q", said.String())
	}
	said.Reset()
	applyGateway(getenv(gw), &said)
	if said.Len() != 0 {
		t.Errorf("a good one said %q", said.String())
	}
}

// --npm-registry and --pypi-index reach every npx and uvx the daemon starts,
// the gateway's own included, as the variables npm and uv read; only an http
// or https URL, and never one carrying a credential.
func TestPackageIndexes(t *testing.T) {
	set := map[string]string{}
	setenv := func(k, v string) error { set[k] = v; return nil }
	if err := packageIndexes("", "", setenv); err != nil || len(set) != 0 {
		t.Errorf("no indexes = %v, set %v; want the tools' own settings", err, set)
	}
	const npm, pypi = "https://artifactory.example.com/api/npm/npm/", "https://artifactory.example.com/api/pypi/pypi/simple"
	if err := packageIndexes(npm, pypi, setenv); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"npm_config_registry": npm, "UV_DEFAULT_INDEX": pypi, "UV_INDEX_URL": pypi}
	if !maps.Equal(set, want) {
		t.Errorf("set %v, want %v", set, want)
	}
	for _, bad := range []string{"artifactory.example.com", "file:///etc", "https://", "%zz", "https://me:t0ken@artifactory.example.com/"} {
		if err := packageIndexes(bad, "", setenv); err == nil {
			t.Errorf("--npm-registry %q was accepted", bad)
		}
		if err := packageIndexes("", bad, setenv); err == nil {
			t.Errorf("--pypi-index %q was accepted", bad)
		}
	}
	if err := packageIndexes("", "https://me:t0ken@example.com/", setenv); err == nil || strings.Contains(err.Error(), "t0ken") {
		t.Errorf("a credential in the URL: %v; want refused, without echoing it", err)
	}
	failing := func(string, string) error { return errors.New("no env") }
	if err := packageIndexes(npm, "", failing); err == nil {
		t.Error("a failed setenv was not reported")
	}
	for _, flag := range []string{"--npm-registry", "--pypi-index"} {
		if err := cmdServe(context.Background(), []string{flag, "ftp://x"}); err == nil || !strings.Contains(err.Error(), flag) {
			t.Errorf("serve with a bad %s: %v", flag, err)
		}
	}
}

// The defaults are what somebody gets without saying anything, and they are
// the numbers the docs and the usage text promise.
func TestDefaultCaps(t *testing.T) {
	if sessionsPerProfile != 8 || supervisor.AutoMachineFloor != 16 {
		t.Errorf("defaults = %d, %d; want 8, 16", sessionsPerProfile, supervisor.AutoMachineFloor)
	}
}

func TestShouldDetach(t *testing.T) {
	noEnv := func(string) string { return "" }

	t.Run("detaches by default at a terminal", func(t *testing.T) {
		if !shouldDetach(false, noEnv, "linux") {
			t.Error("shouldDetach returned false for a normal terminal start, want true")
		}
	})

	t.Run("detaches at a macOS terminal opened from the Dock", func(t *testing.T) {
		iterm := func(k string) string {
			if k == "XPC_SERVICE_NAME" {
				return "application.com.googlecode.iterm2.1234.5678"
			}
			return ""
		}
		if !shouldDetach(false, iterm, "darwin") {
			t.Error("shouldDetach returned false at a macOS terminal, want true")
		}
	})

	t.Run("stays in the foreground when asked", func(t *testing.T) {
		if shouldDetach(true, noEnv, "linux") {
			t.Error("shouldDetach returned true with --foreground set, want false")
		}
	})

	t.Run("stays in the foreground under systemd or launchd", func(t *testing.T) {
		systemd := func(k string) string {
			if k == "INVOCATION_ID" {
				return "unit-1"
			}
			return ""
		}
		if shouldDetach(false, systemd, "linux") {
			t.Error("shouldDetach returned true under systemd, want false")
		}
		launchd := func(k string) string {
			if k == "XPC_SERVICE_NAME" {
				return "com.agentrq.agentrqd"
			}
			return ""
		}
		if shouldDetach(false, launchd, "darwin") {
			t.Error("shouldDetach returned true under launchd, want false")
		}
	})
}

func TestBackgroundArgsPrependForegroundFlag(t *testing.T) {
	got := backgroundArgs([]string{"--profile", "work", "--verbose"})
	want := []string{"serve", "--foreground", "--profile", "work", "--verbose"}
	if !slices.Equal(got, want) {
		t.Errorf("backgroundArgs returned %v, want %v", got, want)
	}
}

func TestStartBackground(t *testing.T) {
	t.Run("starts a detached child with serve --foreground and logs to the config folder", func(t *testing.T) {
		dir := t.TempDir()
		var gotBin string
		var gotArgs []string
		var gotLog string
		previous := startDetached
		t.Cleanup(func() { startDetached = previous })
		startDetached = func(bin string, args []string, logFile *os.File) (int, error) {
			gotBin = bin
			gotArgs = args
			gotLog = logFile.Name()
			return 4242, nil
		}

		if err := startBackground(dir, []string{"--profile", "work"}, time.Now()); err != nil {
			t.Fatalf("startBackground returned error: %v", err)
		}
		if gotBin == "" {
			t.Error("startBackground did not resolve the executable path")
		}
		wantArgs := []string{"serve", "--foreground", "--profile", "work"}
		if !slices.Equal(gotArgs, wantArgs) {
			t.Errorf("detached child received args %v, want %v", gotArgs, wantArgs)
		}
		wantLog := filepath.Join(dir, "agentrqd.log")
		if gotLog != wantLog {
			t.Errorf("detached child log file was %q, want %q", gotLog, wantLog)
		}
	})

	t.Run("leaves a running daemon alone", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
		called := false
		previous := startDetached
		t.Cleanup(func() { startDetached = previous })
		startDetached = func(string, []string, *os.File) (int, error) {
			called = true
			return 0, nil
		}

		if err := startBackground(dir, nil, time.Now()); err != nil {
			t.Fatalf("startBackground returned error: %v", err)
		}
		if called {
			t.Error("startBackground spawned a second daemon beside a running one")
		}
	})

	t.Run("starts over a fresh report whose daemon has exited", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: gonePID}); err != nil {
			t.Fatal(err)
		}
		called := false
		previous := startDetached
		t.Cleanup(func() { startDetached = previous })
		startDetached = func(string, []string, *os.File) (int, error) {
			called = true
			return 4242, nil
		}

		if err := startBackground(dir, nil, time.Now()); err != nil {
			t.Fatalf("startBackground returned error: %v", err)
		}
		if !called {
			t.Error("startBackground refused to start because of a dead daemon's report")
		}
	})

	t.Run("reports when the binary path cannot be found", func(t *testing.T) {
		executable = func() (string, error) { return "", errors.New("no /proc here") }
		t.Cleanup(func() { executable = os.Executable })

		if err := startBackground(t.TempDir(), nil, time.Now()); err == nil {
			t.Error("startBackground succeeded without an executable path")
		}
	})

	t.Run("reports when the log file cannot be opened", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if err := startBackground(missing, nil, time.Now()); err == nil {
			t.Error("startBackground succeeded when the log directory did not exist")
		}
	})

	t.Run("reports when starting the detached child fails", func(t *testing.T) {
		previous := startDetached
		t.Cleanup(func() { startDetached = previous })
		startDetached = func(string, []string, *os.File) (int, error) {
			return 0, errors.New("permission denied")
		}

		if err := startBackground(t.TempDir(), nil, time.Now()); err == nil {
			t.Error("startBackground succeeded when starting the child failed")
		}
	})
}

func TestRunDetached(t *testing.T) {
	t.Run("spawns a detached process and returns its pid", func(t *testing.T) {
		logFile, err := os.CreateTemp(t.TempDir(), "agentrqd-*.log")
		if err != nil {
			t.Fatal(err)
		}
		defer logFile.Close()

		pid, err := runDetached(os.Args[0], []string{"-test.run=^$"}, logFile)
		if err != nil {
			t.Fatalf("runDetached returned error: %v", err)
		}
		if pid <= 0 {
			t.Errorf("runDetached returned pid %d, want a positive pid", pid)
		}
	})

	t.Run("returns an error when the binary does not exist", func(t *testing.T) {
		logFile, err := os.CreateTemp(t.TempDir(), "agentrqd-*.log")
		if err != nil {
			t.Fatal(err)
		}
		defer logFile.Close()

		if _, err := runDetached(filepath.Join(t.TempDir(), "missing"), nil, logFile); err == nil {
			t.Error("runDetached succeeded for a missing binary")
		}
	})
}

func TestCmdServeDetachesByDefaultWhenEnrolled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("NOTIFY_SOCKET", "")
	t.Setenv("XPC_SERVICE_NAME", "")

	st, err := stores()
	if err != nil {
		t.Fatal(err)
	}
	f, err := (config.File{}).Add(config.Profile{
		ID:        "default",
		ServerURL: "https://app.agentrq.com",
		MachineID: "m1",
		UserID:    "u1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.save(f); err != nil {
		t.Fatal(err)
	}

	var gotArgs []string
	previous := startDetached
	t.Cleanup(func() { startDetached = previous })
	startDetached = func(_ string, args []string, _ *os.File) (int, error) {
		gotArgs = args
		return 5555, nil
	}

	if err := cmdServe(context.Background(), []string{"--profile", "default"}); err != nil {
		t.Fatalf("cmdServe returned error: %v", err)
	}
	want := []string{"serve", "--foreground", "--profile", "default"}
	if !slices.Equal(gotArgs, want) {
		t.Errorf("cmdServe detached with %v, want %v", gotArgs, want)
	}
}

func TestStopDaemon(t *testing.T) {
	t.Run("signals the running daemon and waits for its status report to clear", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}

		var stoppedPID int
		previousSignal := signalStop
		previousWait := stopWait
		previousPoll := stopPoll
		t.Cleanup(func() {
			signalStop = previousSignal
			stopWait = previousWait
			stopPoll = previousPoll
		})
		stopWait = 50 * time.Millisecond
		stopPoll = 5 * time.Millisecond
		signalStop = func(pid int) error {
			stoppedPID = pid
			go func() {
				time.Sleep(10 * time.Millisecond)
				localstatus.Clear(dir)
			}()
			return nil
		}

		if err := stopDaemon(dir, time.Now()); err != nil {
			t.Fatalf("stopDaemon returned error: %v", err)
		}
		if stoppedPID != os.Getpid() {
			t.Errorf("stopDaemon signalled pid %d, want %d", stoppedPID, os.Getpid())
		}
		if _, err := os.Stat(localstatus.Path(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("status file still exists after stopDaemon: %v", err)
		}
	})

	t.Run("clears the status file after the wait when the process exits without removing it", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}

		previousSignal := signalStop
		previousWait := stopWait
		previousPoll := stopPoll
		t.Cleanup(func() {
			signalStop = previousSignal
			stopWait = previousWait
			stopPoll = previousPoll
		})
		stopWait = 10 * time.Millisecond
		stopPoll = 5 * time.Millisecond
		signalStop = func(int) error { return nil }

		if err := stopDaemon(dir, time.Now()); err != nil {
			t.Fatalf("stopDaemon returned error: %v", err)
		}
		if _, err := os.Stat(localstatus.Path(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("status file still exists after stopDaemon: %v", err)
		}
	})

	t.Run("succeeds quietly when no daemon is running", func(t *testing.T) {
		if err := stopDaemon(t.TempDir(), time.Now()); err != nil {
			t.Fatalf("stopDaemon returned error when not running: %v", err)
		}
	})

	t.Run("clears a stale report when the daemon was already gone", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
		if err := stopDaemon(dir, time.Now().Add(localstatus.Stale+time.Minute)); err != nil {
			t.Fatalf("stopDaemon returned error on a stale report: %v", err)
		}
		if _, err := os.Stat(localstatus.Path(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stale status file still exists: %v", err)
		}
	})

	t.Run("clears a fresh report whose daemon has exited without signalling it", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: gonePID}); err != nil {
			t.Fatal(err)
		}
		previous := signalStop
		t.Cleanup(func() { signalStop = previous })
		signalStop = func(int) error {
			t.Error("stopDaemon signalled a process that has exited")
			return nil
		}

		if err := stopDaemon(dir, time.Now()); err != nil {
			t.Fatalf("stopDaemon returned error for an exited daemon: %v", err)
		}
		if _, err := os.Stat(localstatus.Path(dir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the exited daemon's report still exists: %v", err)
		}
	})

	t.Run("reports an unreadable status file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(localstatus.Path(dir), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := stopDaemon(dir, time.Now()); err == nil {
			t.Error("stopDaemon succeeded with a corrupt status file")
		}
	})

	t.Run("reports when signalling the daemon fails", func(t *testing.T) {
		dir := t.TempDir()
		if err := localstatus.Write(dir, localstatus.File{PID: os.Getpid()}); err != nil {
			t.Fatal(err)
		}
		previous := signalStop
		t.Cleanup(func() { signalStop = previous })
		signalStop = func(int) error { return errors.New("operation not permitted") }

		if err := stopDaemon(dir, time.Now()); err == nil {
			t.Error("stopDaemon succeeded when signalStop failed")
		}
	})
}

func TestCmdStopAndRun(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)

	if err := run(context.Background(), []string{"stop"}); err != nil {
		t.Fatalf("run stop returned error: %v", err)
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("APPDATA", "")
	t.Setenv("USERPROFILE", "")
	if err := cmdStop(); err == nil {
		t.Error("cmdStop succeeded without a user config directory")
	}
}

// gonePID is a pid no test machine is running: Linux allocates from the
// bottom of a range ending here, and Windows pids are multiples of four.
const gonePID = 1<<22 - 1

func TestStopProcessReportsMissingPID(t *testing.T) {
	if err := stopProcess(gonePID); err == nil {
		t.Error("stopProcess succeeded for a non-existent pid")
	}
}

func TestProcessAlive(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Error("processAlive says this test process is not running")
	}
	for _, pid := range []int{gonePID, 0, -1} {
		if processAlive(pid) {
			t.Errorf("processAlive(%d) = true, want false", pid)
		}
	}
}

// captureStdout returns what fn printed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = previous }()
	fn()
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestPrintRunningSaysAnExitedDaemonIsNotRunning(t *testing.T) {
	dir := t.TempDir()
	if err := localstatus.Write(dir, localstatus.File{PID: gonePID}); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, func() { printRunning(dir) })
	if !strings.Contains(out, "Not running") || strings.Contains(out, "Running as pid") {
		t.Errorf("status for an exited daemon printed:\n%s", out)
	}
}
