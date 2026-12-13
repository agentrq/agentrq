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

const (
	modulePath     = "github.com/agentrq/agentrq/backend"
	commercialSPDX = "SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial"
	agplSPDX       = "SPDX-License-Identifier: AGPL-3.0-only"
)

// commercialPackageImports lists every Go file under root that carries the
// AGPL licence line yet imports a package whose files carry the commercial one, other
// than the server's entry file. It holds wherever commercial code lives: the
// edition, and any commercial add-on in addons/<name>, which an AGPL file
// importing would link into the open-source binary.
func commercialPackageImports(root string) ([]string, error) {
	type file struct {
		rel        string
		comm, agpl bool
		imports    []string
	}
	var files []file
	commercialDirs := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			name := d.Name()
			if name == "testdata" || name == "node_modules" || (rel != "." && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"))) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		head := strings.Join(strings.SplitN(string(src), "\n", 9)[:min(8, strings.Count(string(src), "\n")+1)], "\n")
		fl := file{rel: rel, comm: strings.Contains(head, commercialSPDX), agpl: strings.Contains(head, agplSPDX)}
		for _, spec := range f.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			fl.imports = append(fl.imports, imp)
		}
		if fl.comm {
			commercialDirs[filepath.ToSlash(filepath.Dir(rel))] = true
		}
		files = append(files, fl)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var found []string
	for _, f := range files {
		// A file with no licence line, a generated mock, is not ours to judge.
		if !f.agpl || f.rel == entryFile {
			continue
		}
		for _, imp := range f.imports {
			if dir, ok := strings.CutPrefix(imp, modulePath+"/"); ok && commercialDirs[dir] {
				found = append(found, f.rel+": "+imp)
			}
		}
	}
	return found, nil
}

// No AGPL file imports commercial code, wherever it lives.
func TestNoAGPLFileImportsCommercialCode(t *testing.T) {
	found, err := commercialPackageImports(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) > 0 {
		t.Fatalf("an AGPL file imports commercial code; only %s may:\n%s", entryFile, strings.Join(found, "\n"))
	}
}

// The check finds an AGPL file importing a commercial add-on, and lets a
// commercial file, the entry file and a free add-on through.
func TestTheLicenceCheckCatchesAnAGPLImportOfACommercialAddOn(t *testing.T) {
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
	const agpl = "// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial\n\n"
	const comm = "// " + commercialSPDX + "\n\n"
	write("addons/paid/paid.go", comm+"package paid\n")
	write("addons/free/free.go", agpl+"package free\n")
	write("addons/addons.go", agpl+"package addons\n\nimport (\n\t_ \""+modulePath+"/addons/free\"\n\t_ \""+modulePath+"/addons/paid\"\n)\n")
	write("commercial/register.go", comm+"package commercial\n\nimport _ \""+modulePath+"/addons/paid\"\n")
	write(entryFile, agpl+"//go:build commercial\n\npackage main\n\nimport _ \""+modulePath+"/addons/paid\"\n")
	write("internal/app/app_test.go", agpl+"package app\n\nimport _ \""+modulePath+"/addons/paid\"\n")
	write("short.go", "package x")
	write("internal/mocks/mock.go", "package mocks\n\nimport _ \""+modulePath+"/addons/paid\"\n")
	write("_hidden/x.go", agpl+"package x\n\nimport _ \""+modulePath+"/addons/paid\"\n")

	found, err := commercialPackageImports(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"addons/addons.go: " + modulePath + "/addons/paid",
		"internal/app/app_test.go: " + modulePath + "/addons/paid",
	}
	if !reflect.DeepEqual(found, want) {
		t.Fatalf("found %q, want %q", found, want)
	}

	write("broken.go", "package")
	if _, err := commercialPackageImports(root); err == nil {
		t.Fatal("a file that does not parse passed")
	}
	if _, err := commercialPackageImports(filepath.Join(root, "missing")); err == nil {
		t.Fatal("a missing root passed")
	}
}
