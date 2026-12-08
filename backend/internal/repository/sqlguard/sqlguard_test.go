// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sqlguard

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSQLTextIsConstant_RejectsInjectedSQL checks the guard against the
// base package's files plus one more: every injection in it is reported, on its
// line, and nothing that is safe is.
func TestSQLTextIsConstant_RejectsInjectedSQL(t *testing.T) {
	const badSrc = `package base

import (
	"fmt"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func (r *repository) sqlProbe(req TaskFilter, tc model.ToolCall, cond model.Task, col string) {
	var rows []model.Task
	sub := r.conn(nil).Model(&model.Message{}).Select("task_id")
	r.conn(nil).Where("title = '" + req.Filter + "'")
	r.conn(nil).Where(fmt.Sprintf("status = '%s'", col))
	r.conn(nil).Order(req.Filter)
	r.conn(nil).Exec(tc.ToolName)
	r.conn(nil).First(&tc, col)
	r.conn(nil).Where("title = ?", req.Filter).First(&model.Task{}, 1)
	r.conn(nil).Where("id IN (?)", sub).Where(sub).Where(&cond).Find(&rows, cond)
	r.conn(nil).Where(fmt.Sprintf("LIMIT %d", len(rows)))
}

func listTasks(r *repository, req TaskFilter, metadataExpr string) {
	r.conn(nil).Where("a = " + metadataExpr + " AND b = " + req.Assignee)
}

func untyped(r *repository, col string) {
	r.conn(nil).Where(("a = " + col))
	r.conn(nil).Where(unknownText)
}
`
	fset, imp := SourceTypes()
	files := PackageFiles(t, fset, "../base")
	bad, err := parser.ParseFile(fset, "probe.go", badSrc, 0)
	if err != nil {
		t.Fatal(err)
	}
	// An allowed fragment is not reported; the package's own are not
	// looked at here.
	found, used := Check(fset, imp, append(files, bad), map[string]string{"listTasks:metadataExpr": "allowed"})
	if !used["listTasks:metadataExpr"] {
		t.Error("the allowed fragment was not seen")
	}
	var got []string
	for _, f := range found {
		if f.Pos.Filename != "probe.go" {
			continue
		}
		got = append(got, fmt.Sprintf("%d %s %s(%s)", f.Pos.Line, f.Fn, f.Method, f.Fragment))
	}
	want := []string{
		"12 sqlProbe Where(req.Filter)",
		"13 sqlProbe Where(col)",
		"14 sqlProbe Order(req.Filter)",
		"15 sqlProbe Exec(tc.ToolName)",
		"16 sqlProbe First(col)",
		"23 listTasks Where(req.Assignee)",
		"27 untyped Where(col)",
		"28 untyped Where(unknownText)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the guard reported\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// reports records what a check reported, a fatal report ending it.
type reports struct{ errors, fatals []string }

type fatal struct{}

func (r *reports) Helper() {}
func (r *reports) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}
func (r *reports) Fatal(args ...any) {
	r.fatals = append(r.fatals, fmt.Sprint(args...))
	panic(fatal{})
}

// run is Run on dir, reporting to the returned record.
func run(dir string, allowed map[string]string) (r *reports) {
	r = &reports{}
	defer func() {
		if p := recover(); p != nil && p != (fatal{}) {
			panic(p)
		}
	}()
	Run(r, dir, allowed)
	return r
}

// Run reports each fragment built at run time, and each allowed one that
// is gone; a package that does not parse, or a folder that is not one,
// stops it.
func TestRun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("repo.go", "package repo\n\ntype db struct{}\n\nfunc (db) Where(q string) {}\n\nfunc find(d db, q string) { d.Where(\"a = \" + q) }\n")
	write("repo_test.go", "package repo\n\nfunc probe(d db, q string) { d.Where(q) }\n")
	r := run(dir, map[string]string{"gone:x": "no longer"})
	if len(r.errors) != 2 || !strings.Contains(r.errors[0], "from q at") || !strings.Contains(r.errors[1], "gone:x is allowed") {
		t.Errorf("reported %q", r.errors)
	}
	if r := run(dir, map[string]string{"find:q": "allowed"}); len(r.errors) != 0 {
		t.Errorf("an allowed fragment reported %q", r.errors)
	}
	write("broken.go", "package repo\n\nfunc (")
	if r := run(dir, nil); len(r.fatals) != 1 {
		t.Errorf("a file that does not parse: %+v", r)
	}
	if r := run("[", nil); len(r.fatals) != 1 {
		t.Errorf("a folder that is no pattern: %+v", r)
	}
}

// Without types, a composite literal or its address is no text, and
// anything else is.
func TestConstantOrNotTextWithoutTypes(t *testing.T) {
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	for src, want := range map[string]bool{"&Model{}": true, "Model{}": true, "q": false, "*q": false} {
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if got := constantOrNotText(info, e); got != want {
			t.Errorf("%s: %v, want %v", src, got, want)
		}
	}
}
