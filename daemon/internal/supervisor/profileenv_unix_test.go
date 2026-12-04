// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package supervisor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
)

// fakeShell writes a "shell" that prints out and exits with code, whatever it
// is asked to run.
func fakeShell(t *testing.T, out string, code int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fakesh")
	script := "#!/bin/sh\nprintf '" + out + "'\nexit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const m = profileEnvMarker

// What a profile prints itself is not read, nor a shell's own bookkeeping; a
// value holding the marker, as $_ does, does not end the environment; and an
// exit status a profile's last command left is not a failure.
func TestReadShellEnvReadsBetweenTheMarkers(t *testing.T) {
	shell := fakeShell(t, `Welcome back\n`+m+`NPM_TOKEN=s3cret\0PWD=/tmp\0SHLVL=2\0_=`+m+`\0LAST=`+m+`\0MULTI=a\nb\0junk\0`+m+`bye\n`, 1)
	got, err := readShellEnv(t.Context(), shell)
	if err != nil {
		t.Fatalf("readShellEnv: %v", err)
	}
	if want := []string{"NPM_TOKEN=s3cret", "LAST=" + m, "MULTI=a\nb"}; !slices.Equal(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
}

// A shell that printed no environment, an empty one, or that could not be
// run at all is an error, and agents keep the daemon's environment.
func TestReadShellEnvFailsWithNoEnvironment(t *testing.T) {
	for name, shell := range map[string]string{
		"nothing printed": fakeShell(t, `hello\n`, 0),
		"no closing mark": fakeShell(t, m+`NPM_TOKEN=s3cret\0`, 0),
		"empty":           fakeShell(t, m+m, 0),
		"missing shell":   filepath.Join(t.TempDir(), "nosuchshell"),
	} {
		if got, err := readShellEnv(t.Context(), shell); !errors.Is(err, errNoProfileEnv) || got != nil {
			t.Errorf("%s: read %q, %v; want errNoProfileEnv", name, got, err)
		}
	}
}

// A real POSIX shell, run as a login shell, reads the profile in HOME, and
// its env prints NUL-separated: this is the platform check for `env -0`.
func TestReadShellEnvReadsARealProfile(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("echo profile banner\nexport AGENTRQ_TEST_PROFILE='from the profile'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("ENV", "")
	got, err := readShellEnv(t.Context(), "/bin/sh")
	if err != nil {
		t.Fatalf("readShellEnv: %v", err)
	}
	if !slices.Contains(got, "AGENTRQ_TEST_PROFILE=from the profile") {
		t.Errorf("the profile's export is missing from %q", got)
	}
}

// The daemon reads $SHELL's environment and keeps what it adds, saying so in
// its own log.
func TestLoadProfileEnvKeepsWhatTheShellAdds(t *testing.T) {
	t.Setenv("SHELL", fakeShell(t, m+`AGENTRQ_TEST_ADDED=yes\0`+m, 0))
	var logged bytes.Buffer
	profileLog.Store(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { profileLog.Store(nil) })
	if got := loadProfileEnv(); !slices.Equal(got, []string{"AGENTRQ_TEST_ADDED=yes"}) {
		t.Errorf("loadProfileEnv = %q, want what the shell added", got)
	}
	if !strings.Contains(logged.String(), "added=1") {
		t.Errorf("logged %q, want the count added", logged.String())
	}
}

// terminalShellHelper is set in the environment of this test binary when it
// runs as the daemon at a terminal, for TestReadShellEnvAtATerminal.
const terminalShellHelper = "AGENTRQD_TEST_TERMINAL_SHELL"

// Run as the daemon in a terminal (`serve --foreground`), it reads the shell
// it is given and prints what it read.
func TestReadShellEnvAtATerminalHelper(t *testing.T) {
	shell := os.Getenv(terminalShellHelper)
	if shell == "" {
		t.Skip("run by TestReadShellEnvAtATerminal")
	}
	got, err := readShellEnv(t.Context(), shell)
	fmt.Printf("read %q, %v\n", got, err)
}

// An interactive shell touches its terminal. Read in a background group of
// the daemon's terminal (`serve --foreground`), it was stopped there, and the
// read timed out with nothing every time; in a session of its own it has no
// terminal to be stopped by.
func TestReadShellEnvAtATerminal(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "ttysh")
	script := "#!/bin/sh\nstty sane </dev/tty 2>/dev/null\nprintf '" + m + `NPM_TOKEN=s3cret\0` + m + "'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), profileEnvTimeout/2)
	defer cancel()
	tty, err := pty.Start(ctx, pty.Spec{
		Argv: []string{os.Args[0], "-test.run=^TestReadShellEnvAtATerminalHelper$", "-test.v"},
		Dir:  t.TempDir(),
		Env:  append(os.Environ(), terminalShellHelper+"="+shell),
	})
	if err != nil {
		t.Fatal(err)
	}
	// A pty's reads do not end when its process does: read until the line,
	// or until the helper has exited and the read is cut off.
	lines := make(chan string)
	go func() {
		var out bytes.Buffer
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			out.Write(buf[:n])
			if strings.Contains(out.String(), "<nil>") || err != nil {
				lines <- out.String()
				return
			}
		}
	}()
	select {
	case out := <-lines:
		if !strings.Contains(out, `read ["NPM_TOKEN=s3cret"], <nil>`) {
			t.Errorf("at a terminal the shell was not read: %q", out)
		}
	case <-ctx.Done():
		t.Error("at a terminal the shell was stopped, and the read timed out")
	}
	_ = tty.Close()
	_, _ = tty.Wait()
}

// At the daemon's start the profile is read before it returns, so no launch
// waits on it, and with the daemon's logger.
func TestLoadProfileEnvReadsBeforeItReturns(t *testing.T) {
	read := false
	was := profileEnv
	profileEnv = func() []string { read = true; return nil }
	t.Cleanup(func() { profileEnv = was; profileLog.Store(nil) })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	LoadProfileEnv(log)
	if !read || profileLogger() != log {
		t.Errorf("read %v, logger kept %v; want both", read, profileLogger() == log)
	}
}

// npxOnly writes an executable npx that prints out, in a folder of its own,
// which is not on the test's PATH.
func npxOnly(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npx"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// npx on the profile's PATH only (nvm, Homebrew) is found there; anything
// else is left for os/exec and the pty to look up as before.
func TestCommandInLooksUpTheProfilesPath(t *testing.T) {
	dir := npxOnly(t, "#!/bin/sh\n")
	notExec := t.TempDir()
	if err := os.WriteFile(filepath.Join(notExec, "npx"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(notExec, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin")
	profile := []string{"PATH=" + notExec + ":" + dir}
	if got, want := commandIn(profile, "npx"), filepath.Join(dir, "npx"); got != want {
		t.Errorf("commandIn = %q, want %q", got, want)
	}
	for name, c := range map[string]struct {
		env  []string
		name string
	}{
		"the daemon's own PATH": {[]string{"PATH=/usr/bin"}, "npx"},
		"a path":                {profile, "./npx"},
		"a parent":              {profile, ".."},
		"not there":             {profile, "claude"},
		"no PATH":               {nil, "npx"},
	} {
		if got := commandIn(c.env, c.name); got != c.name {
			t.Errorf("%s: commandIn = %q, want %q as given", name, got, c.name)
		}
	}
}

// An agent whose npx is on the profile's PATH only starts with it.
func TestAnAgentStartsWithNpxFromTheProfilesPath(t *testing.T) {
	dir := npxOnly(t, "#!/bin/sh\n")
	withProfileEnv(t, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 1)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	spec, _ := st.last()
	if want := filepath.Join(dir, "npx"); len(spec.Argv) == 0 || spec.Argv[0] != want {
		t.Errorf("argv = %v, want it to start %s", spec.Argv, want)
	}
}

// running reports whether pid is a process still running: gone, or a zombie
// its new parent has yet to reap, it is not.
func running(pid int) bool {
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	stat := strings.TrimSpace(string(out))
	return stat != "" && !strings.HasPrefix(stat, "Z")
}

// A profile that hangs is ended with whatever it started, not just the shell.
func TestATimedOutProfileTakesItsChildrenWithIt(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	shell := filepath.Join(t.TempDir(), "hangsh")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nsleep 300 &\necho $! > "+pidFile+"\nwait\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := readShellEnv(ctx, shell); !errors.Is(err, errNoProfileEnv) {
		t.Fatalf("readShellEnv: %v, want errNoProfileEnv", err)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	for deadline := time.Now().Add(5 * time.Second); running(pid); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatal("the profile's child outlived the timeout")
		}
	}
}

// The gateway lookups run the profile's npx with its variables: the registry
// token an .npmrc names, here echoed back as an agent id.
func TestTheGatewayLookupsSeeTheProfile(t *testing.T) {
	dir := npxOnly(t, "#!/bin/sh\nprintf '{\"agents\":[{\"id\":\"%s\"}],\"models\":[{\"id\":\"%s\"}],\"authMethods\":[{\"id\":\"%s\"}]}' \"$NPM_TOKEN\" \"$NPM_TOKEN\" \"$NPM_TOKEN\"\n")
	withProfileEnv(t, "NPM_TOKEN=from-profile", "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if got := ListAcpAgents(t.Context()); len(got) != 1 || got[0].ID != "from-profile" {
		t.Errorf("ListAcpAgents = %+v, want npx to see the profile's token", got)
	}
	if got := ListAcpModels(t.Context(), t.TempDir(), "codex-acp", []string{"OPENAI_API_KEY=k"}).Models; len(got) != 1 || got[0].ID != "from-profile" {
		t.Errorf("ListAcpModels = %+v, want npx to see the profile's token", got)
	}
	if got := ListAcpAuthMethods(t.Context(), "codex-acp"); len(got.Methods) != 1 || got.Methods[0].ID != "from-profile" {
		t.Errorf("ListAcpAuthMethods = %+v, want npx to see the profile's token", got)
	}
}
