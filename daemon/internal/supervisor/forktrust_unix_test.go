// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package supervisor

import (
	"os"
	"path/filepath"
	"testing"
)

// A list kept in a dotfiles folder is written there, and its link stays one.
func TestALinkedGeminiListStaysALink(t *testing.T) {
	home := trustHome(t)
	from, top := forkFolders(t, home)
	link := trustInGemini(t, home, nil)
	dotfiles := trustInGemini(t, realPath(t.TempDir()), map[string]string{from: geminiTrustFolder})
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dotfiles, link); err != nil {
		t.Fatal(err)
	}
	if _, err := inheritTrust(nil, home, from, top, top); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v, %v", info, err)
	}
	if geminiRules(t, dotfiles)[top] != geminiTrustFolder {
		t.Error("the fork is not in the linked list")
	}
}

func TestAGeminiListThatCannotBeWrittenSaysWhy(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	home := trustHome(t)
	from, top := forkFolders(t, home)
	dir := filepath.Dir(trustInGemini(t, home, map[string]string{from: geminiTrustFolder}))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if agents, err := inheritTrust(nil, home, from, top, top); err == nil || agents != nil {
		t.Errorf("inheritTrust = %v, %v", agents, err)
	}
}
