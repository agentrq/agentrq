// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

func TestInFork(t *testing.T) {
	home := realPath(t.TempDir())
	s := New((&recordingStarter{}).start)
	s.Home = home
	forks := filepath.Join(home, ".agentrq", "forks")
	for dir, want := range map[string]bool{
		filepath.Join(forks, ownID):                  true,
		filepath.Join(forks, ownID, "sub", "folder"): true,
		forks:                                  false,
		filepath.Join(forks, "links-panel"):    false,
		filepath.Join(home, ".agentrq", ownID): false,
		filepath.Join(home, "code"):            false,
		"relative":                             false,
	} {
		if real, got := s.InFork(dir); got != want || got && real != dir {
			t.Errorf("InFork(%q) = %q, %v; want %v", dir, real, got, want)
		}
	}

	s.Home = ""
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if _, ok := s.InFork(filepath.Join(forks, ownID)); ok {
		t.Error("a fork's folder with no home to look in")
	}
}

// A worktree's main checkout can turn "approve all" off for it, so a fork's
// servers are approved by name; another launch's are left as they were.
func TestAForksServersAreApprovedByName(t *testing.T) {
	from := t.TempDir()
	writeFile(t, filepath.Join(from, MCPConfigName), `{"mcpServers":{"own":{"command":"x"}}}`)
	writeFile(t, filepath.Join(from, ClaudeSettingsDir, ClaudeSettingsName), `{"disabledMcpjsonServers":["off"]}`)
	s := New((&recordingStarter{}).start)
	s.ForksDir = t.TempDir()

	fork := claudeRequest(t, 1)
	fork.Dir, fork.Fork = "", &wire.ForkSpec{ID: ownID, From: from}
	plain := claudeRequest(t, 2)
	plain.Dir = from
	for _, c := range []struct {
		req  Request
		want []string
	}{
		{fork, []string{"agentrq-workspace", "own"}},
		{plain, []string{"agentrq-workspace"}},
	} {
		sess, err := s.Start(t.Context(), "work", c.req)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Permissions            struct{ Allow []string }
			EnabledMcpjsonServers  []string
			DisabledMcpjsonServers []string
		}
		if err := json.Unmarshal([]byte(readFile(t, filepath.Join(sess.Dir, ClaudeSettingsDir, ClaudeSettingsName))), &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.EnabledMcpjsonServers, c.want) {
			t.Errorf("session %d: enabled = %q, want %q", sess.ID, got.EnabledMcpjsonServers, c.want)
		}
		if !slices.Equal(got.Permissions.Allow, []string{"mcp__agentrq-workspace__*"}) {
			t.Errorf("session %d: allowed the tools of %q", sess.ID, got.Permissions.Allow)
		}
		if !slices.Equal(got.DisabledMcpjsonServers, []string{"off"}) {
			t.Errorf("session %d: disabled = %q", sess.ID, got.DisabledMcpjsonServers)
		}
	}
}

func TestAForksUnreadableMCPConfigIsNotApproved(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, MCPConfigName), "{")
	if _, err := WriteForkClaudeSettings(dir, "agentrq-workspace"); !errors.Is(err, ErrForeignConfig) {
		t.Errorf("err = %v", err)
	}
}
