// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The image copies backend/ one folder at a time, so a new top-level package
// left out builds everywhere but there: backend/audit was, and main's image
// stopped building. Every folder of backend/ holding Go code is copied.
func TestTheImageCopiesEveryPackage(t *testing.T) {
	dockerfile, err := os.ReadFile("../../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("../..")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if !e.IsDir() || !holdsGo(t, filepath.Join("../..", e.Name())) {
			continue
		}
		checked++
		if line := "COPY backend/" + e.Name() + " " + e.Name() + "\n"; !strings.Contains(string(dockerfile), line) {
			t.Errorf("the Dockerfile does not copy backend/%s: add %q", e.Name(), strings.TrimSpace(line))
		}
	}
	if checked < 5 {
		t.Fatalf("found %d folders with Go code under backend/, want the addon, addons, audit, cmd and internal at least", checked)
	}
}

// holdsGo reports whether dir or a folder under it holds a .go file.
func holdsGo(t *testing.T, dir string) bool {
	t.Helper()
	found := false
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}
