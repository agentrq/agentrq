// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// clusterCode is the code whose errors must all be constants: cluster
// mode's packages, as backend/.golangci.yml scopes its errors.New ban.
var clusterCode = regexp.MustCompile(`internal/(app/cluster[a-z_]*\.go|controller/(cluster[a-z]*|ownedaccounts|nodelease)/|service/(cluster[a-z]*|pglisten)/|repository/(cluster[a-z]*|nodelease)/|handler/api/middleware/(clusteraccount|daemonaccount)/)`)

// errorRefusals is why a call in src makes an error that wraps no
// constant: an errors.New, or an fmt.Errorf whose format has no %w or whose
// arguments name no ErrX. A %w may sit anywhere in the format, so a
// message keeps its text byte for byte.
func errorRefusals(fset *token.FileSet, f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		at := fset.Position(call.Pos()).String()
		switch {
		case pkg.Name == "errors" && sel.Sel.Name == "New":
			out = append(out, at+": errors.New: use a constant, type err string")
		case pkg.Name == "fmt" && sel.Sel.Name == "Errorf":
			if !wrapsAConstant(call) {
				out = append(out, at+": fmt.Errorf wraps no ErrX constant with %w")
			}
		}
		return true
	})
	return out
}

// wrapsAConstant is whether an fmt.Errorf call's format, a literal, has a
// %w, and one of its arguments is an ErrX, its package's or another's.
func wrapsAConstant(call *ast.CallExpr) bool {
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok {
		return false
	}
	format, err := strconv.Unquote(lit.Value)
	if err != nil || !strings.Contains(format, "%w") {
		return false
	}
	for _, arg := range call.Args[1:] {
		name := ""
		switch a := arg.(type) {
		case *ast.Ident:
			name = a.Name
		case *ast.SelectorExpr:
			name = a.Sel.Name
		}
		if strings.HasPrefix(name, "Err") {
			return true
		}
	}
	return false
}

// Every error cluster mode's code makes wraps a constant of a package, so a
// caller tells it with errors.Is, and its text, which operators read,
// changes only with the constant.
func TestClusterErrorsWrapAConstant(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	internal := filepath.Dir(filepath.Dir(here))
	checked := 0
	err := filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || !clusterCode.MatchString(filepath.ToSlash(path)) {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		checked++
		for _, refusal := range errorRefusals(fset, f) {
			t.Error(refusal)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("checked %d files: the cluster code moved", checked)
	}
}

// The check refuses each way to make an error that wraps no constant, and
// lets the ways that do pass.
func TestTheErrorCheckRefusesAnErrorWithoutAConstant(t *testing.T) {
	const src = `package x

func f() {
	_ = errors.New("bare")
	_ = fmt.Errorf("no wrap %d", 1)
	_ = fmt.Errorf("wraps a cause only: %w", err)
	_ = fmt.Errorf(format, ErrX)
	_ = fmt.Errorf("%w: %q", ErrX, v)
	_ = fmt.Errorf("address %q %w", v, ErrX)
	_ = fmt.Errorf("%w: %w", other.ErrY, err)
	_ = fmt.Sprintf("not an error %d", 1)
	_ = g()
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := errorRefusals(fset, f)
	want := []string{
		"x.go:4:6: errors.New: use a constant, type err string",
		"x.go:5:6: fmt.Errorf wraps no ErrX constant with %w",
		"x.go:6:6: fmt.Errorf wraps no ErrX constant with %w",
		"x.go:7:6: fmt.Errorf wraps no ErrX constant with %w",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("refused:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
