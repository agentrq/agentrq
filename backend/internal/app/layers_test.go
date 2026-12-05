// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

const backendModule = "github.com/agentrq/agentrq/backend/"

// packageImports is what one package imports of the backend's own packages,
// by path inside the module: from its code, and from its tests.
type packageImports struct{ code, tests []string }

// backendImports reads the imports of every package under internal/, keyed by
// its path inside the module, internal/repository/base say.
func backendImports(t *testing.T) map[string]*packageImports {
	t.Helper()
	internal, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("finding the backend failed: %v", err)
	}
	backend := filepath.Dir(internal)
	pkgs := map[string]*packageImports{}
	err = filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		dir, err := filepath.Rel(backend, filepath.Dir(path))
		if err != nil {
			return err
		}
		imps := pkgs[filepath.ToSlash(dir)]
		if imps == nil {
			imps = &packageImports{}
			pkgs[filepath.ToSlash(dir)] = imps
		}
		into := &imps.code
		if strings.HasSuffix(path, "_test.go") {
			into = &imps.tests
		}
		for _, imp := range f.Imports {
			if p, ours := strings.CutPrefix(strings.Trim(imp.Path.Value, `"`), backendModule); ours {
				*into = append(*into, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the backend failed: %v", err)
	}
	return pkgs
}

// within says whether pkg is root or a package under it.
func within(pkg, root string) bool {
	return pkg == root || strings.HasPrefix(pkg, root+"/")
}

// importChain is how importing start reaches a package under banned through
// the code of the packages in between: the chain of imports down to it, or
// nil. Tests are never followed, as nothing imports them.
func importChain(pkgs map[string]*packageImports, start []string, banned string) []string {
	by := map[string]string{}
	var queue []string
	visit := func(p, from string) {
		if _, seen := by[p]; !seen {
			by[p] = from
			queue = append(queue, p)
		}
	}
	for _, p := range start {
		visit(p, "")
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if within(p, banned) {
			chain := []string{p}
			for from := by[p]; from != ""; from = by[from] {
				chain = append([]string{from}, chain...)
			}
			return chain
		}
		if imps := pkgs[p]; imps != nil {
			for _, next := range imps.code {
				visit(next, p)
			}
		}
	}
	return nil
}

// The repository knows only primitive types and models. Nothing it is built
// from imports the controllers' entities, directly or through another
// package, and neither do its tests, so a fixture cannot pull them back in.
// Who made a request reaches it through data/attribution instead.
func TestRepositoryImportsNoEntities(t *testing.T) {
	pkgs := backendImports(t)
	checked := 0
	for _, pkg := range slices.Sorted(maps.Keys(pkgs)) {
		if !within(pkg, "internal/repository") {
			continue
		}
		checked++
		imps := pkgs[pkg]
		if chain := importChain(pkgs, slices.Concat(imps.code, imps.tests), "internal/data/entity"); chain != nil {
			t.Errorf("%s imports %s: the repository must know only primitive types and models", pkg, strings.Join(chain, " → "))
		}
	}
	if checked == 0 {
		t.Fatal("found no repository source to check")
	}
}

// Handlers face callers and talk to controllers, in entities, so their code
// imports no model and nothing of the repository's, its errors included:
// those reach them as entity errors. Their tests may, to build a real one.
func TestHandlersImportNoModelsOrRepository(t *testing.T) {
	pkgs := backendImports(t)
	rules := []struct {
		under  string
		banned []string
	}{
		{under: "internal/handler", banned: []string{"internal/data/model", "internal/repository"}},
		// The workspace MCP server is a handler too: the agent's transport.
		{under: "internal/controller/mcp", banned: []string{"internal/data/model", "internal/repository"}},
		// The API mappers turn entities into views: no model, so a view is never
		// built straight from a stored row.
		{under: "internal/mapper/api", banned: []string{"internal/data/model", "internal/repository"}},
	}
	for _, r := range rules {
		checked := 0
		for _, pkg := range slices.Sorted(maps.Keys(pkgs)) {
			if !within(pkg, r.under) {
				continue
			}
			checked++
			for _, imp := range slices.Compact(slices.Sorted(slices.Values(pkgs[pkg].code))) {
				for _, banned := range r.banned {
					if within(imp, banned) {
						t.Errorf("%s imports %s: a handler talks to controllers, in entities", pkg, imp)
					}
				}
			}
		}
		if checked == 0 {
			t.Errorf("found no package under %s to check", r.under)
		}
	}
}

// A handler tests for an error under entity's name and the repository returns
// it under its own: both must be the one value.
func TestDataErrorsAreOneValueUnderEachName(t *testing.T) {
	for _, c := range []struct {
		name                string
		repo, ent, dataerrs error
	}{
		{"not found", base.ErrNotFound, entity.ErrNotFound, dataerr.ErrNotFound},
		{"version conflict", base.ErrVersionConflict, entity.ErrVersionConflict, dataerr.ErrVersionConflict},
	} {
		if c.repo != c.dataerrs || c.ent != c.dataerrs || c.dataerrs.Error() != c.name {
			t.Errorf("%s: the repository's %v, entity's %v and dataerr's %v are not one value saying %q", c.name, c.repo, c.ent, c.dataerrs, c.name)
		}
	}
}

// The guard finds an import made through other packages, does not take a
// package whose name only starts like the banned one, follows no tests, and
// stops on a cycle.
func TestImportChain(t *testing.T) {
	const banned = "internal/data/entity"
	pkgs := map[string]*packageImports{
		"a":         {code: []string{"b"}, tests: []string{"t"}},
		"b":         {code: []string{"c", "a"}},
		"c":         {code: []string{"internal/data/entity/crud"}},
		"t":         {code: []string{"internal/data/entity/err"}},
		"lookalike": {code: []string{"internal/data/entityx"}},
		"cycle":     {code: []string{"loop"}, tests: []string{"c"}},
		"loop":      {code: []string{"cycle"}},
	}
	cases := []struct {
		start, want []string
	}{
		{start: []string{"internal/data/entity/crud"}, want: []string{"internal/data/entity/crud"}},
		{start: []string{"a"}, want: []string{"a", "b", "c", "internal/data/entity/crud"}},
		{start: []string{"t"}, want: []string{"t", "internal/data/entity/err"}},
		{start: []string{"lookalike"}},
		{start: []string{"cycle"}},
		{start: []string{"unknown"}},
	}
	for _, c := range cases {
		if got := importChain(pkgs, c.start, banned); !slices.Equal(got, c.want) {
			t.Errorf("importChain(%v) = %v, want %v", c.start, got, c.want)
		}
	}
}
