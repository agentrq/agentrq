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
		if testsMayImportInternal(path) {
			return nil
		}
		for _, imp := range f.Imports {
			if p := strings.Trim(imp.Path.Value, `"`); strings.Contains(p, "/backend/internal/") || strings.HasSuffix(p, "/backend/internal") {
				t.Errorf("%s imports %s: an add-on uses the add-on API (backend/addon) only", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// testsMayImportInternal is whether path is a test that may still build on
// the server's internal packages: the team controllers' and routes' tests,
// which seed a database and read accounts through core's own code, and run
// the routes with the server's own host functions, until they are rewritten
// on the add-on's store. Their code itself may not.
func testsMayImportInternal(path string) bool {
	dir := filepath.ToSlash(filepath.Dir(path))
	return strings.HasSuffix(path, "_test.go") && (dir == "teams/team" || dir == "teams/teamview" || dir == "teams/teamlive" || dir == "teams/teamapi")
}
