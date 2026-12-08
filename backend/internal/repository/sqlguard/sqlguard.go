// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package sqlguard finds SQL text a repository builds at run time: the
// check every repository package runs on its own files, in a test.
package sqlguard

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"sync"
)

// sqlTextArg is, for each GORM method taking SQL text, which argument it is.
var sqlTextArg = map[string]int{
	"Where": 0, "Or": 0, "Not": 0, "Having": 0, "Order": 0, "Group": 0,
	"Select": 0, "Distinct": 0, "Omit": 0, "Joins": 0, "InnerJoins": 0,
	"Table": 0, "Raw": 0, "Exec": 0, "Pluck": 0, "Update": 0, "UpdateColumn": 0,
	"Expr":  0,
	"First": 1, "Find": 1, "Take": 1, "Last": 1, "Delete": 1,
}

// T is the part of a test the checks report to.
type T interface {
	Helper()
	Errorf(format string, args ...any)
	Fatal(args ...any)
}

// Run fails t for each piece of SQL text the package in dir builds at run
// time and allowed does not list, by "function:fragment", and for each
// entry of allowed that no longer builds any. Request input pasted into a
// query is SQL injection; a value must go through ? instead.
func Run(t T, dir string, allowed map[string]string) {
	t.Helper()
	fset, imp := SourceTypes()
	found, used := Check(fset, imp, PackageFiles(t, fset, dir), allowed)
	for _, f := range found {
		t.Errorf("SQL text is built at run time from %s at %s; pass values with ? instead, or, if it is our own constant, list %s as allowed with the reason", f.Fragment, f.Pos, f.Key())
	}
	for key := range allowed {
		if !used[key] {
			t.Errorf("%s is allowed, but no longer builds SQL text at run time; remove it", key)
		}
	}
}

// PackageFiles parses the non-test files in dir.
func PackageFiles(t T, fset *token.FileSet, dir string) []*ast.File {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// Finding is a fragment of SQL text built at run time that is not allowed.
type Finding struct {
	Pos                  token.Position
	Fn, Method, Fragment string
}

// Key is how an allowed fragment is listed.
func (f Finding) Key() string { return f.Fn + ":" + f.Fragment }

// SourceTypes loads every import from source, so a model, a subquery or a
// column slice is known not to be text. The importer keeps what it loaded,
// so the checks share one and GORM is type-checked once.
var SourceTypes = sync.OnceValues(func() (*token.FileSet, types.Importer) {
	fset := token.NewFileSet()
	return fset, importer.ForCompiler(fset, "source", nil)
})

// Check type-checks files as one package and reports the SQL fragments
// built at run time that allowed does not list, and the allowed ones seen.
func Check(fset *token.FileSet, imp types.Importer, files []*ast.File, allowed map[string]string) (found []Finding, used map[string]bool) {
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	conf := types.Config{Importer: imp, Error: func(error) {}}
	name := "package"
	if len(files) > 0 {
		name = files[0].Name.Name
	}
	_, _ = conf.Check(name, fset, files, info)

	used = map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				i, ok := sqlTextArg[sel.Sel.Name]
				if !ok || i >= len(call.Args) {
					return true
				}
				for _, part := range dynamicFragments(info, call.Args[i]) {
					finding := Finding{fset.Position(part.Pos()), fn.Name.Name, sel.Sel.Name, types.ExprString(part)}
					if _, ok := allowed[finding.Key()]; ok {
						used[finding.Key()] = true
						continue
					}
					found = append(found, finding)
				}
				return true
			})
		}
	}
	return found, used
}

// dynamicFragments splits SQL text into the parts not known when it is
// compiled: the non-constant operands of a + or of fmt.Sprintf, or e itself.
func dynamicFragments(info *types.Info, e ast.Expr) []ast.Expr {
	if constantOrNotText(info, e) {
		return nil
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return dynamicFragments(info, x.X)
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			return append(dynamicFragments(info, x.X), dynamicFragments(info, x.Y)...)
		}
	case *ast.CallExpr:
		if types.ExprString(x.Fun) == "fmt.Sprintf" && len(x.Args) > 0 && constantOrNotText(info, x.Args[0]) {
			var parts []ast.Expr
			for _, a := range x.Args[1:] {
				parts = append(parts, dynamicFragments(info, a)...)
			}
			return parts
		}
	}
	return []ast.Expr{e}
}

// constantOrNotText reports whether e is a compile-time constant, or is not
// text at all (a model, a subquery, a column slice). An expression whose type
// could not be worked out is text unless it is a composite literal.
func constantOrNotText(info *types.Info, e ast.Expr) bool {
	tv, ok := info.Types[e]
	if ok && tv.Value != nil {
		return true
	}
	if ok && tv.Type != nil && tv.Type != types.Typ[types.Invalid] {
		b, isBasic := tv.Type.Underlying().(*types.Basic)
		return !isBasic || b.Info()&types.IsString == 0
	}
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = u.X
	}
	_, isLit := e.(*ast.CompositeLit)
	return isLit
}
