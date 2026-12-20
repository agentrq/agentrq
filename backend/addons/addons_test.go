// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addons

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// An add-on in this repository is built on the add-on API alone, as one in
// another repository must be: no file of it, code or test, imports the
// server's internal packages. Go would allow it here, inside the server's
// module, so this test is what keeps the boundary.
func TestAddOnsImportNothingInternal(t *testing.T) {
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			if p := strings.Trim(imp.Path.Value, `"`); serverInternal(p) {
				t.Errorf("%s imports %s: an add-on uses the add-on API (backend/addon) only", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// serverInternal is whether the import path p is the server's internal
// package or one under it: an element internal right after backend. Whole
// elements are compared, so that a package whose name merely starts with
// internal is not taken for one.
func serverInternal(p string) bool {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		if parts[i-1] == "backend" && parts[i] == "internal" {
			return true
		}
	}
	return false
}

func TestServerInternal(t *testing.T) {
	const backend = "github.com/agentrq/agentrq/backend/"
	for p, want := range map[string]bool{
		backend + "internal":                true,
		backend + "internal/data/model":     true,
		backend + "internalx":               false,
		backend + "addon":                   false,
		backend + "addon/addontest":         false,
		backend + "addons/teams/teamrepo":   false,
		backend + "addons/teams/internal/x": false,
	} {
		if got := serverInternal(p); got != want {
			t.Errorf("serverInternal(%q) = %v, want %v", p, got, want)
		}
	}
}
