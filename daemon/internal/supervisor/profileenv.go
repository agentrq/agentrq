// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// profileEnvTimeout bounds reading the login shell's environment: a profile
// that loads nvm takes a second or two, one that waits on something never
// ends, and agents then start with the daemon's own environment.
const profileEnvTimeout = 10 * time.Second

// profileEnvMarker brackets the environment in the shell's output, so what a
// profile prints itself (a banner, a fortune) is not read as variables. It is
// printed in two halves: a shell sets $_ to the last argument it ran with,
// and a whole marker there would close the environment half way through.
const profileEnvMarker = "__AGENTRQD_PROFILE_ENV__"

const printProfileEnvMarker = "printf '%s%s' '__AGENTRQD_PROFILE' '_ENV__'"

// profileEnv is what the person's login shell exports that the daemon's own
// environment lacks, and its PATH, for agents and the gateway lookups to
// start with. Read once: a profile changed later takes effect when the
// daemon restarts.
//
// systemd and launchd start the daemon without the shell profile, and one
// started at a terminal keeps that terminal's environment for good, so a
// variable exported in ~/.zshrc or ~/.profile was missing: npx then fetched
// acp-gateway from a private registry without the NPM_TOKEN its .npmrc names,
// and got the 401 the same command at a terminal never does.
var profileEnv = sync.OnceValue(loadProfileEnv)

// profileLog hears how reading the profile went; unset, the default logger.
var profileLog atomic.Pointer[slog.Logger]

// LoadProfileEnv reads the login shell's environment as the daemon starts,
// before it connects: a launch that waited on it would hold up the
// connection's frames, every session's on the machine, for as long as the
// profile takes.
func LoadProfileEnv(log *slog.Logger) {
	profileLog.Store(log)
	profileEnv()
}

func profileLogger() *slog.Logger {
	if log := profileLog.Load(); log != nil {
		return log
	}
	return slog.Default()
}

func loadProfileEnv() []string {
	return profileDelta(os.Environ(), os.Getenv, runtime.GOOS, readShellEnv)
}

// profileDelta is what the login shell sets that env lacks, and its PATH,
// which a profile puts npx on: nothing on Windows, which has no profile. It
// is read however the daemon was started: one started at a terminal keeps
// that terminal's environment through every restart and update from the
// panel, so a token exported after it first started never reached the
// gateway. A value the daemon was given (its unit, environment.d, --proxy,
// the terminal) is kept over the profile's.
func profileDelta(env []string, getenv func(string) string, goos string, read func(ctx context.Context, shell string) ([]string, error)) []string {
	if goos == "windows" {
		return nil
	}
	shell := getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), profileEnvTimeout)
	defer cancel()
	vars, err := read(ctx, shell)
	if err != nil {
		profileLogger().Warn("could not read the login shell's environment; agents start with the daemon's", "shell", shell, "err", err)
		return nil
	}
	have := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		have[k] = v
	}
	var delta []string
	for _, kv := range vars {
		k, v, _ := strings.Cut(kv, "=")
		if old, ok := have[k]; !ok || (k == "PATH" && old != v) {
			delta = append(delta, kv)
		}
	}
	profileLogger().Info("agents start with the login shell's environment", "shell", shell, "added", len(delta))
	return delta
}

// shellOwnVars are a shell's own bookkeeping, not anything a profile set.
var shellOwnVars = map[string]bool{"PWD": true, "OLDPWD": true, "SHLVL": true, "_": true}

// errNoProfileEnv is a shell that ran but printed no environment between the
// markers: not a POSIX-style shell, or an env without -0.
var errNoProfileEnv = errors.New("the login shell printed no environment")

// readShellEnv runs shell as an interactive login shell, which reads the
// profiles a terminal does, and returns the environment it ends up with.
func readShellEnv(ctx context.Context, shell string) ([]string, error) {
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c",
		printProfileEnvMarker+"; command env -0; "+printProfileEnvMarker)
	// Something the profile started can hold stdout open after the shell ends,
	// or outlive it: a timeout ends the shell's whole process group.
	cmd.WaitDelay = time.Second
	ownGroup(cmd)
	out, err := cmd.Output()
	// An interactive shell's exit status is its profile's last command's, so
	// the output decides: complete, it is read whatever the status.
	start := bytes.Index(out, []byte(profileEnvMarker))
	end := bytes.LastIndex(out, []byte(profileEnvMarker))
	if start < 0 || end == start {
		return nil, errors.Join(errNoProfileEnv, err)
	}
	var vars []string
	for _, kv := range strings.Split(string(out[start+len(profileEnvMarker):end]), "\x00") {
		k, _, ok := strings.Cut(kv, "=")
		if ok && k != "" && !shellOwnVars[k] {
			vars = append(vars, kv)
		}
	}
	if len(vars) == 0 {
		return nil, errNoProfileEnv
	}
	return vars, nil
}

// withVars is env with each of vars set in it, in place or added.
func withVars(env, vars []string) []string {
	out := slices.Clone(env)
	at := map[string]int{}
	for i, kv := range out {
		k, _, _ := strings.Cut(kv, "=")
		at[k] = i
	}
	for _, kv := range vars {
		k, _, _ := strings.Cut(kv, "=")
		if i, ok := at[k]; ok {
			out[i] = kv
			continue
		}
		at[k] = len(out)
		out = append(out, kv)
	}
	return out
}

// commandIn is where the PATH in env finds name, when that PATH is not the
// daemon's own: os/exec and the pty look a bare name up on the daemon's PATH,
// so npx only on the profile's (nvm, Homebrew) was never found. Otherwise
// name, for them to look up as before.
func commandIn(env []string, name string) string {
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
		}
	}
	// Only a bare name is looked up, never a path a request could steer.
	if runtime.GOOS == "windows" || filepath.Base(name) != name || strings.Contains(name, "..") || path == os.Getenv("PATH") {
		return name
	}
	for _, dir := range filepath.SplitList(path) {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return name
}
