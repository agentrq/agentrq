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
	// tableSQL is SQL that makes or drops the users table.
	tableSQL = regexp.MustCompile(`(?i)\b(create|drop)\s+table\s+(if\s+(not\s+)?exists\s+)?["'` + "`" + `]?users\b`)
	gormRows = []string{"Model", "Create", "Save", "First", "Find", "Take", "Last", "Scan", "Delete", "AutoMigrate", "FirstOrCreate", "FirstOrInit", "FindInBatches", "HasTable", "DropTable", "Table", "CreateInBatches", "CreateTable"}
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

// Only the upgrade of an earlier release's users table, and the move lock,
// name it: anything else would miss the accounts an add-on keeps, and stop
// working where the table is not there. None of them makes or drops it.
func TestOnlyTheUpgradeNamesUsers(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fset, files := token.NewFileSet(), 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			// The add-on's side of the move.
			if rel == filepath.Join("addon", "addontest") || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		// addon/accounts.go gives the table its public name.
		store := filepath.Join("internal", "repository", "accounts")
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || rel == filepath.Join("addon", "accounts.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		files++
		if made := tableMadeOrDropped(fset, f); len(made) > 0 {
			t.Errorf("%v: the server never makes or drops the users table", made)
		}
		if rel == filepath.Join(store, "upgrade.go") || rel == filepath.Join(store, "lock.go") {
			return nil
		}
		for _, use := range usersTableUses(fset, f) {
			t.Errorf("%s: go through addon.Accounts", use)
		}
		return nil
	})
	if err != nil || files < 100 {
		t.Fatalf("read %d files: %v", files, err)
	}
}

// tableMadeOrDropped are the places in a file that would make or drop the
// users table.
func tableMadeOrDropped(fset *token.FileSet, f *ast.File) []string {
	var found []string
	for _, use := range usersTableUses(fset, f) {
		if _, what, _ := strings.Cut(use, ": "); strings.HasPrefix(what, "AutoMigrate ") || strings.HasPrefix(what, "DropTable ") || strings.HasPrefix(what, "CreateTable ") {
			found = append(found, use)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if x, ok := n.(*ast.BasicLit); ok && x.Kind == token.STRING && tableSQL.MatchString(x.Value) {
			found = append(found, fset.Position(x.Pos()).String()+": "+x.Value)
		}
		return true
	})
	return found
}

func TestTheUsersTableIsNeverMadeOrDropped_SeesEachWay(t *testing.T) {
	const src = `package probe
func f(tx *gorm.DB) {
	tx.AutoMigrate(&model.User{})
	tx.Migrator().CreateTable(&model.User{})
	tx.Migrator().DropTable(&model.User{})
	tx.Exec("DROP TABLE IF EXISTS users")
	tx.Exec("CREATE TABLE users (id bigint)")
	tx.Migrator().AddColumn(&model.User{}, "DeletedAt")
	tx.Exec("DROP TABLE webhooks")
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "probe.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, use := range tableMadeOrDropped(fset, f) {
		lines = append(lines, strings.Split(use, ":")[1])
	}
	slices.Sort(lines)
	if want := []string{"3", "4", "5", "6", "7"}; !slices.Equal(lines, want) {
		t.Errorf("seen on lines %v, want %v", lines, want)
	}
}

func TestOnlyTheUpgradeNamesUsers_SeesEachWay(t *testing.T) {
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
