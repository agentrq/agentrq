// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package extension

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const commercialPath = "github.com/agentrq/agentrq/backend/commercial"

// entryFile is the one file outside backend/commercial/ that may import it.
const entryFile = "cmd/server/commercial.go"

// commercialImports lists every Go file under root (the backend module) that
// imports the commercial edition from outside backend/commercial/, other than
// the server's entry file. Every file is read, whatever its build tags, tests
// included: a tag is exactly how such an import would hide.
func commercialImports(root string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			// Folders Go itself never builds, and the edition's own.
			if rel == "commercial" || name == "testdata" || name == "node_modules" ||
				(rel != "." && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || rel == entryFile {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			if imp == commercialPath || strings.HasPrefix(imp, commercialPath+"/") {
				found = append(found, rel+": "+imp)
			}
		}
		return nil
	})
	return found, err
}

// Core never imports the commercial edition: only the server's tagged entry
// file does, so the open-source binary never links it.
func TestNothingOutsideCommercialImportsIt(t *testing.T) {
	found, err := commercialImports(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("only %s may import %s; also imported by:\n%s", entryFile, commercialPath, strings.Join(found, "\n"))
	}
}

// The check fails on a planted import, under any build tag and in a test file,
// and lets the edition import itself and the entry file import it.
func TestTheImportCheckCatchesAPlantedImport(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("internal/app/app.go", "package app\n\nimport _ \""+commercialPath+"\"\n")
	write("internal/app/hidden.go", "//go:build commercial\n\npackage app\n\nimport x \""+commercialPath+"/internal/project\"\n\nvar _ = x.A\n")
	write("internal/app/app_test.go", "package app\n\nimport (\n\t\"testing\"\n\n\t_ \""+commercialPath+"\"\n)\n\nfunc TestA(*testing.T) {}\n")
	write("internal/app/fine.go", "package app\n\nimport _ \""+commercialPath+"x\"\n")
	write("commercial/internal/project/project.go", "package project\n\nimport _ \""+commercialPath+"\"\n")
	write(entryFile, "//go:build commercial\n\npackage main\n\nimport _ \""+commercialPath+"\"\n")
	write("cmd/server/main.go", "package main\n\nfunc main() {}\n")
	write("internal/app/testdata/x.go", "package x\n\nimport _ \""+commercialPath+"\"\n")
	write("cmd/server/_storage/x.go", "package x\n\nimport _ \""+commercialPath+"\"\n")
	write(".cache/x.go", "package x\n\nimport _ \""+commercialPath+"\"\n")
	write("internal/app/notes.md", "import \""+commercialPath+"\"\n")

	found, err := commercialImports(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/app/app.go: " + commercialPath,
		"internal/app/app_test.go: " + commercialPath,
		"internal/app/hidden.go: " + commercialPath + "/internal/project",
	}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("found %q, want %q", found, want)
	}
}

func TestTheImportCheckReportsWhatItCannotRead(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "broken.go"), []byte("package"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := commercialImports(root); err == nil {
		t.Fatal("a file that does not parse passed")
	}
	if _, err := commercialImports(filepath.Join(root, "missing")); err == nil {
		t.Fatal("a missing root passed")
	}
}
