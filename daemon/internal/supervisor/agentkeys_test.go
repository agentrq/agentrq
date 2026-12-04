// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestAgentKeysAreKeptPerProfileAndAgent(t *testing.T) {
	k := &AgentKeys{Dir: filepath.Join(t.TempDir(), "agent-keys")}
	if err := k.Set("work", "glm-acp-agent", map[string]string{"Z_AI_API_KEY": "zk-1", "Z_REGION": "eu"}); err != nil {
		t.Fatal(err)
	}
	if got := k.Env("work", "glm-acp-agent"); !slices.Equal(got, []string{"Z_AI_API_KEY=zk-1", "Z_REGION=eu"}) {
		t.Errorf("Env = %v", got)
	}
	if !k.IsSet("work", "glm-acp-agent", "Z_AI_API_KEY") || k.IsSet("work", "glm-acp-agent", "OTHER") {
		t.Error("IsSet does not match what was saved")
	}
	// Another account on this machine, or another agent, gets none of them.
	if got := k.Env("home", "glm-acp-agent"); len(got) != 0 {
		t.Errorf("another profile got %v", got)
	}
	if got := k.Env("work", "deepagents"); len(got) != 0 {
		t.Errorf("another agent got %v", got)
	}
}

func TestAgentKeysAreReadableOnlyByThisUser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	dir := filepath.Join(t.TempDir(), "agent-keys")
	k := &AgentKeys{Dir: dir}
	if err := k.Set("work", "glm-acp-agent", map[string]string{"Z_AI_API_KEY": "zk-1"}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "work.json"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s is %o, want %o", path, got, want)
		}
	}
	// A crash's leftover temporary file does not pass its mode on.
	if err := os.WriteFile(filepath.Join(dir, "work.json.tmp"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := k.Set("work", "glm-acp-agent", map[string]string{"Z_AI_API_KEY": "zk-2"}); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "work.json")); info.Mode().Perm() != 0o600 {
		t.Errorf("work.json is %o after a leftover, want 600", info.Mode().Perm())
	}
}

func TestAnEmptyValueRemovesAKey(t *testing.T) {
	k := &AgentKeys{Dir: t.TempDir()}
	if err := k.Set("work", "deepagents", map[string]string{"ANTHROPIC_API_KEY": "a", "OPENAI_API_KEY": "o"}); err != nil {
		t.Fatal(err)
	}
	if err := k.Set("work", "deepagents", map[string]string{"OPENAI_API_KEY": ""}); err != nil {
		t.Fatal(err)
	}
	if got := k.Env("work", "deepagents"); !slices.Equal(got, []string{"ANTHROPIC_API_KEY=a"}) {
		t.Errorf("Env = %v, want only the key left", got)
	}
	if err := k.Set("work", "deepagents", map[string]string{"ANTHROPIC_API_KEY": ""}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(k.Dir, "work.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "deepagents") {
		t.Errorf("an agent with no keys left is still in the file: %s", b)
	}
}

// Whatever an agent declares, no key may change what runs or how.
func TestAKeyCannotBeAVariableThatChangesWhatRuns(t *testing.T) {
	k := &AgentKeys{Dir: t.TempDir()}
	for _, name := range []string{"PATH", "HOME", "NODE_OPTIONS", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES", "NPM_CONFIG_REGISTRY", "lower_case", "1ST", "A-B", ""} {
		if err := k.Set("work", "glm-acp-agent", map[string]string{name: "x"}); !errors.Is(err, ErrBadKey) {
			t.Errorf("Set(%q) = %v, want ErrBadKey", name, err)
		}
	}
	for _, value := range []string{"line\nbreak", "tab\there", strings.Repeat("k", maxKeyValue+1)} {
		if err := k.Set("work", "glm-acp-agent", map[string]string{"Z_AI_API_KEY": value}); !errors.Is(err, ErrBadKey) {
			t.Errorf("Set(%q) = %v, want ErrBadKey", value[:min(len(value), 12)], err)
		}
	}
	if _, err := os.Stat(filepath.Join(k.Dir, "work.json")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a refused key was written")
	}
}

func TestAgentKeysRefuseAnAgentOrProfileThatIsNoName(t *testing.T) {
	k := &AgentKeys{Dir: t.TempDir()}
	if err := k.Set("work", "-x", map[string]string{"K": "v"}); !errors.Is(err, ErrBadParameter) {
		t.Errorf("Set(agent -x) = %v, want ErrBadParameter", err)
	}
	for _, profile := range []string{"", "../up", `a\b`, "a/b"} {
		if err := k.Set(profile, "glm-acp-agent", map[string]string{"K": "v"}); err == nil {
			t.Errorf("Set(profile %q) was accepted", profile)
		}
		if got := k.Env(profile, "glm-acp-agent"); len(got) != 0 {
			t.Errorf("Env(profile %q) = %v", profile, got)
		}
	}
}

// A file that cannot be read is no keys for the agent, and is not written
// over: it may hold keys a person would want back.
func TestAnUnreadableKeyFileIsNotWrittenOver(t *testing.T) {
	k := &AgentKeys{Dir: t.TempDir()}
	path := filepath.Join(k.Dir, "work.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := k.Env("work", "glm-acp-agent"); len(got) != 0 {
		t.Errorf("Env = %v from a broken file", got)
	}
	if err := k.Set("work", "glm-acp-agent", map[string]string{"K": "v"}); err == nil {
		t.Error("Set wrote over a file it could not read")
	}
	if b, _ := os.ReadFile(path); string(b) != "not json" {
		t.Errorf("the file is now %q", b)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil { // read fails other than not-found
		t.Fatal(err)
	}
	if err := k.Set("work", "glm-acp-agent", map[string]string{"K": "v"}); err == nil {
		t.Error("Set succeeded with a folder where the file goes")
	}
}

func TestAKeyThatCannotBeSavedIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	parent := t.TempDir()
	blocker := filepath.Join(parent, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (&AgentKeys{Dir: filepath.Join(blocker, "keys")}).Set("work", "glm-acp-agent", map[string]string{"K": "v"}); err == nil {
		t.Error("Set succeeded where its folder cannot be made")
	}

	locked := filepath.Join(parent, "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := (&AgentKeys{Dir: locked}).Set("work", "glm-acp-agent", map[string]string{"K": "v"}); err == nil {
		t.Error("Set succeeded in a folder it cannot write to")
	}
	// A first save, so nothing to read yet, under a folder it cannot write to:
	// its own folder cannot be made.
	if err := (&AgentKeys{Dir: filepath.Join(locked, "keys")}).Set("work", "glm-acp-agent", map[string]string{"K": "v"}); err == nil || !strings.Contains(err.Error(), "save keys") {
		t.Errorf("Set = %v, want its folder refused", err)
	}

	k := &AgentKeys{Dir: t.TempDir()}
	// The rename fails onto a folder with something in it, and leaves nothing.
	if err := os.MkdirAll(filepath.Join(k.Dir, "work.json", "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := k.write(filepath.Join(k.Dir, "work.json"), keyFile{}); err == nil {
		t.Error("write succeeded onto a folder")
	}
	if _, err := os.Stat(filepath.Join(k.Dir, "work.json.tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Error("a failed save left its temporary file")
	}
}

func TestNoKeyStoreKeepsNothing(t *testing.T) {
	var k *AgentKeys
	if got := k.Env("work", "glm-acp-agent"); len(got) != 0 {
		t.Errorf("Env = %v", got)
	}
	if k.IsSet("work", "glm-acp-agent", "K") {
		t.Error("IsSet with no store")
	}
}

// The gateway, and so the agent, starts with the agent's saved keys; nothing
// else does.
func TestAGatewayStartsWithItsAgentsKeys(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Keys = &AgentKeys{Dir: t.TempDir()}
	if err := s.Keys.Set("work", "glm-acp-agent", map[string]string{"Z_AI_API_KEY": "zk-1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("Z_AI_API_KEY", "from-the-daemon")

	if _, err := s.Start(t.Context(), "work", Request{ID: 1, Kind: KindACPGateway,
		Params: Params{Agent: "glm-acp-agent", ServerName: "agentrq-workspace"},
		Dir:    t.TempDir(), MCPURL: testURL}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	spec, _ := st.last()
	if got := spec.Env[len(spec.Env)-1]; got != "Z_AI_API_KEY=zk-1" {
		t.Errorf("last env entry = %q, want the saved key, after the daemon's own", got)
	}

	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 2)); err != nil {
		t.Fatalf("Start: %v", err)
	}
	spec, _ = st.last()
	if slices.Contains(spec.Env, "Z_AI_API_KEY=zk-1") {
		t.Error("another kind got the agent's key")
	}
}
