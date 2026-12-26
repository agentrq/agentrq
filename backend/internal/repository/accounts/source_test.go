// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	// usersSQL is SQL text that names the users table.
	usersSQL = regexp.MustCompile(`(?i)\b(from|into|update|join|table|exists|on)\s+["'` + "`" + `]?users\b|\busers\.[a-z]|^users$`)
	// gormRows are the gorm methods that take a model or rows of one.
	gormRows = []string{"Model", "Create", "Save", "First", "Find", "Take", "Last", "Scan", "Delete", "AutoMigrate", "FirstOrCreate", "FirstOrInit", "FindInBatches", "HasTable", "DropTable", "Table", "CreateInBatches"}
)

// usersTableUses are the places in a file that read or write the users table:
// SQL that names it, and model.User given to gorm.
func usersTableUses(fset *token.FileSet, f *ast.File) []string {
	var found []string
	report := func(n ast.Node, what string) { found = append(found, fset.Position(n.Pos()).String()+": "+what) }
	isUser := func(n ast.Node) bool {
		is := false
		if n != nil {
			ast.Inspect(n, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "User" {
					pkg, _ := sel.X.(*ast.Ident)
					is = is || pkg != nil && pkg.Name == "model"
				}
				return !is
			})
		}
		return is
	}
	// users are the file's variables that hold a model.User, or some.
	users := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Field:
			if _, fn := x.Type.(*ast.FuncType); !fn && isUser(x.Type) {
				for _, name := range x.Names {
					users[name.Name] = true
				}
			}
		case *ast.ValueSpec:
			if x.Type != nil && isUser(x.Type) {
				for _, name := range x.Names {
					users[name.Name] = true
				}
			}
		case *ast.AssignStmt:
			for i, r := range x.Rhs {
				lit, ok := r.(*ast.CompositeLit)
				if name, isName := x.Lhs[min(i, len(x.Lhs)-1)].(*ast.Ident); ok && isName && isUser(lit.Type) {
					users[name.Name] = true
				}
			}
		}
		return true
	})
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING && usersSQL.MatchString(strings.Trim(x.Value, "`\"")) {
				report(x, x.Value)
			}
		case *ast.SelectorExpr:
			if x.Sel.Name == "AccountsTable" {
				report(x, "AccountsTable")
			}
		case *ast.CallExpr:
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok || !slices.Contains(gormRows, sel.Sel.Name) {
				return true
			}
			for _, arg := range x.Args {
				ref, ok := arg.(*ast.UnaryExpr)
				if !ok || ref.Op != token.AND {
					continue
				}
				name, isName := ref.X.(*ast.Ident)
				if lit, isLit := ref.X.(*ast.CompositeLit); isLit && isUser(lit.Type) || isName && users[name.Name] {
					report(arg, sel.Sel.Name+" of a model.User")
				}
			}
		}
		return true
	})
	return found
}

// Only this package reads or writes the users table: anything else would miss
// the accounts an add-on keeps, and stop working when the table is gone.
func TestOnlyTheStoreNamesUsers(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fset, files := token.NewFileSet(), 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			// The store itself, and the add-on's side of the move.
			if rel == filepath.Join("internal", "repository", "accounts") || rel == filepath.Join("addon", "addontest") || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		// addon/accounts.go gives the table its public name.
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || rel == filepath.Join("addon", "accounts.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files++
		for _, use := range usersTableUses(fset, f) {
			t.Errorf("%s: go through addon.Accounts", use)
		}
		return nil
	})
	if err != nil || files < 100 {
		t.Fatalf("read %d files: %v", files, err)
	}
}

func TestOnlyTheStoreNamesUsers_SeesEachWay(t *testing.T) {
	const src = `package probe
func f(tx *gorm.DB, in model.User, q string) {
	var u model.User
	var us []model.User
	made := model.User{ID: 1}
	tx.First(&u)
	tx.Where("x").Find(&us)
	tx.Create(&made)
	tx.Save(&in)
	tx.Model(&model.User{})
	tx.Raw("SELECT * FROM users WHERE id = ?")
	tx.Joins("JOIN users ON users.id = tasks.user_id")
	tx.Exec("UPDATE users SET id = id")
	tx.Table("users")
	tx.Migrator().HasTable(addon.AccountsTable)

	var task model.Task
	tx.First(&task)
	log("the users who signed up", in.Email, "users_seen")
	send(&u)
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "probe.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, use := range usersTableUses(fset, f) {
		lines = append(lines, strings.Split(use, ":")[1])
	}
	slices.Sort(lines)
	if want := []string{"10", "11", "12", "13", "14", "15", "6", "7", "8", "9"}; !slices.Equal(lines, want) {
		t.Errorf("seen on lines %v, want %v", lines, want)
	}
}
