// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"slices"
	"testing"
)

// withProfileEnv makes the login shell's exports vars for one test.
func withProfileEnv(t *testing.T, vars ...string) {
	t.Helper()
	was := profileEnv
	profileEnv = func() []string { return vars }
	t.Cleanup(func() { profileEnv = was })
}

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// Started by systemd or launchd, the daemon never read the person's profile,
// so what it exports that the daemon lacks is added: here a token an .npmrc
// names, and the PATH that has npx on it. A value the service was given, a
// proxy here, stays the service's.
func TestProfileDeltaIsWhatTheLoginShellAdds(t *testing.T) {
	var asked string
	read := func(_ context.Context, shell string) ([]string, error) {
		asked = shell
		return []string{"HOME=/home/me", "PATH=/home/me/.nvm/bin:/usr/bin", "HTTPS_PROXY=", "NPM_TOKEN=s3cret"}, nil
	}
	env := []string{"HOME=/home/me", "PATH=/usr/bin", "HTTPS_PROXY=http://proxy:3128", "INVOCATION_ID=abc"}
	got := profileDelta(env, envOf(map[string]string{"INVOCATION_ID": "abc", "SHELL": "/bin/zsh"}), "linux", read)
	if want := []string{"PATH=/home/me/.nvm/bin:/usr/bin", "NPM_TOKEN=s3cret"}; !slices.Equal(got, want) {
		t.Errorf("delta = %v, want %v", got, want)
	}
	if asked != "/bin/zsh" {
		t.Errorf("read %q, want the person's SHELL", asked)
	}

	// launchd's job, with no SHELL: the POSIX shell's profile is still read.
	profileDelta(env, envOf(map[string]string{"XPC_SERVICE_NAME": "com.agentrq.agentrqd"}), "darwin", read)
	if asked != "/bin/sh" {
		t.Errorf("read %q, want /bin/sh with no SHELL", asked)
	}
}

// Nothing is read at a terminal, which already read the profile, or on
// Windows, which has none; and a shell that cannot be read leaves the
// daemon's environment as it is.
func TestProfileDeltaIsNothingWhenThereIsNoProfileToRead(t *testing.T) {
	read := func(context.Context, string) ([]string, error) {
		t.Error("read the login shell")
		return []string{"NPM_TOKEN=s3cret"}, nil
	}
	if got := profileDelta(nil, envOf(nil), "linux", read); got != nil {
		t.Errorf("at a terminal: %v, want nothing", got)
	}
	if got := profileDelta(nil, envOf(map[string]string{"INVOCATION_ID": "abc"}), "windows", read); got != nil {
		t.Errorf("on windows: %v, want nothing", got)
	}
	failing := func(context.Context, string) ([]string, error) { return nil, errNoProfileEnv }
	if got := profileDelta(nil, envOf(map[string]string{"INVOCATION_ID": "abc"}), "linux", failing); got != nil {
		t.Errorf("with an unreadable shell: %v, want nothing", got)
	}
}

func TestWithVarsSetsInPlaceOrAdds(t *testing.T) {
	env := []string{"A=1", "PATH=/usr/bin"}
	got := withVars(env, []string{"PATH=/opt/bin:/usr/bin", "NPM_TOKEN=t"})
	if want := []string{"A=1", "PATH=/opt/bin:/usr/bin", "NPM_TOKEN=t"}; !slices.Equal(got, want) {
		t.Errorf("withVars = %v, want %v", got, want)
	}
	if env[1] != "PATH=/usr/bin" {
		t.Error("withVars changed the environment it was given")
	}
}

// Every agent, and git, starts with what the profile exports, and its PATH
// in place of the daemon's.
func TestGitEnvCarriesTheProfile(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	withProfileEnv(t, "PATH=/opt/node/bin:/usr/bin", "NPM_TOKEN=s3cret")
	env := gitEnv()
	for _, want := range []string{"PATH=/opt/node/bin:/usr/bin", "NPM_TOKEN=s3cret", "GIT_TERMINAL_PROMPT=0"} {
		if !slices.Contains(env, want) {
			t.Errorf("env lacks %s", want)
		}
	}
	if slices.Contains(env, "PATH=/usr/bin") {
		t.Error("env kept the daemon's PATH over the profile's")
	}
}

// A GIT_TERMINAL_PROMPT the profile sets is the person's, like one the
// daemon was started with.
func TestGitEnvKeepsAPromptSettingTheProfileMade(t *testing.T) {
	withProfileEnv(t, "GIT_TERMINAL_PROMPT=1")
	if n := len(slices.DeleteFunc(gitEnv(), func(kv string) bool { return kv != "GIT_TERMINAL_PROMPT=1" })); n != 1 {
		t.Errorf("GIT_TERMINAL_PROMPT=1 appears %d times, want once", n)
	}
	if slices.Contains(gitEnv(), "GIT_TERMINAL_PROMPT=0") {
		t.Error("the prompt was turned off over the profile's setting")
	}
}
