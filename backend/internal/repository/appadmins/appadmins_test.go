// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appadmins

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// gormConn is a DBConn on one *gorm.DB.
type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

func open(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func migrated(t *testing.T, db *gorm.DB) *gorm.DB {
	t.Helper()
	if err := db.AutoMigrate(&model.AppAdmin{}, &model.AppAdminOIDC{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	return migrated(t, open(t, sqlite.Open(filepath.Join(t.TempDir(), "admins.db")+"?_pragma=busy_timeout(5000)")))
}

// postgresDB is a new migrated database on AGENTRQ_TEST_POSTGRES_DSN's
// server, dropped when the test ends; or a skip.
func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	server := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN")
	if server == "" {
		t.Skip("AGENTRQ_TEST_POSTGRES_DSN is not set")
	}
	admin := open(t, postgres.Open(server))
	name := fmt.Sprintf("app_admins_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	return migrated(t, open(t, postgres.Open(server+" dbname="+name)))
}

// onBoth runs test on SQLite, and on Postgres when the server is set.
func onBoth(t *testing.T, test func(t *testing.T, db *gorm.DB)) {
	t.Run("sqlite", func(t *testing.T) { test(t, sqliteDB(t)) })
	t.Run("postgres", func(t *testing.T) { test(t, postgresDB(t)) })
}

func TestAnAdminsLife(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
		create := func(id int64, email string) bool {
			t.Helper()
			ok, err := r.Create(ctx, model.AppAdmin{ID: id, Email: email, CreatedAt: at})
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if !create(10, "ada@example.com") || create(11, "ada@example.com") {
			t.Fatal("an email is one admin's: want the first created and the second not")
		}
		if ok, err := r.Active(ctx, 10, 0); ok || err != nil {
			t.Fatalf("active with no provider = %v, %v", ok, err)
		}
		for _, p := range []model.AppAdminOIDC{{SignInID: 5}, {Enabled: true, SignInID: 5}} {
			if err := r.SaveOIDC(ctx, p); err != nil {
				t.Fatal(err)
			}
			for signInID, want := range map[int64]bool{4: false, 5: p.Enabled} {
				if ok, err := r.Active(ctx, 10, signInID); ok != want || err != nil {
					t.Fatalf("provider on %v, a session of %d: active = %v, %v", p.Enabled, signInID, ok, err)
				}
			}
		}
		if id, err := r.SignIn(ctx, "ada@example.com", at.Add(time.Hour)); id != 10 || err != nil {
			t.Fatalf("sign in = %d, %v; want 10", id, err)
		}
		if id, err := r.SignIn(ctx, "eve@example.com", at); id != 0 || err != nil {
			t.Fatalf("a stranger's sign in = %d, %v; want 0", id, err)
		}

		if ok, err := r.Delete(ctx, 10, at.Add(2*time.Hour)); !ok || err != nil {
			t.Fatalf("delete = %v, %v", ok, err)
		}
		if ok, _ := r.Active(ctx, 10, 5); ok {
			t.Error("a deleted admin is active")
		}
		for _, email := range []string{"ada@example.com", model.DeletedEmail(10)} {
			if id, _ := r.SignIn(ctx, email, at); id != 0 {
				t.Errorf("a deleted admin signed in as %s", email)
			}
		}
		// A deleted row never changes, and its address is free again.
		if ok, err := r.Delete(ctx, 10, at.Add(9*time.Hour)); ok || err != nil {
			t.Errorf("a second delete = %v, %v; want false", ok, err)
		}
		if !create(12, "ada@example.com") {
			t.Error("a deleted admin's email could not be added again")
		}

		got, err := r.List(ctx)
		if err != nil || len(got) != 2 {
			t.Fatalf("list = %v, %v", got, err)
		}
		old := got[0]
		if old.ID != 10 || old.Email != model.DeletedEmail(10) || !old.CreatedAt.Equal(at) ||
			old.DeletedAt == nil || !old.DeletedAt.Equal(at.Add(2*time.Hour)) || old.LastSignedInAt == nil || !old.LastSignedInAt.Equal(at.Add(time.Hour)) {
			t.Errorf("the deleted row = %+v", old)
		}
		if got[1].ID != 12 || got[1].DeletedAt != nil || got[1].LastSignedInAt != nil {
			t.Errorf("the new row = %+v", got[1])
		}
	})
}

// An admin deleted on v0.28.3 kept its address after a prefix: it goes, and
// the row stays. One who is not deleted keeps theirs.
func TestEraseDeleted(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
		if err := db.Create([]model.AppAdmin{
			{ID: 8, Email: "deleted_00000000008_ada@example.com", CreatedAt: at, DeletedAt: &at},
			{ID: 9, Email: "bob@example.com", CreatedAt: at},
		}).Error; err != nil {
			t.Fatal(err)
		}
		// The second time finds nothing to erase.
		for range 2 {
			if err := r.EraseDeleted(ctx); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := r.List(ctx)
		if err != nil || len(rows) != 2 {
			t.Fatalf("rows = %+v, %v", rows, err)
		}
		if rows[0].Email != "00000000008@deleted" || rows[0].DeletedAt == nil || !rows[0].DeletedAt.Equal(at) {
			t.Errorf("the deleted admin = %+v", rows[0])
		}
		if rows[1].Email != "bob@example.com" || rows[1].DeletedAt != nil {
			t.Errorf("the other admin = %+v", rows[1])
		}
	})
}

func TestEraseDeletedSaysWhenItCannot(t *testing.T) {
	failing := errors.New("injected")
	fail := func(tx *gorm.DB) { _ = tx.AddError(failing) }
	for name, register := range map[string]func(db *gorm.DB) error{
		"reading": func(db *gorm.DB) error { return db.Callback().Query().Before("gorm:query").Register("fail", fail) },
		"erasing": func(db *gorm.DB) error { return db.Callback().Update().Before("gorm:update").Register("fail", fail) },
	} {
		db, at := sqliteDB(t), time.Now()
		if err := db.Create(&model.AppAdmin{ID: 8, Email: "deleted_00000000008_ada@example.com", CreatedAt: at, DeletedAt: &at}).Error; err != nil {
			t.Fatal(err)
		}
		if err := register(db); err != nil {
			t.Fatal(err)
		}
		if err := New(gormConn{db}).EraseDeleted(context.Background()); !errors.Is(err, failing) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// created_at is written once: no later save through the model moves it.
func TestCreatedAtNeverChanges(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		at := time.Date(2026, 12, 24, 6, 0, 0, 0, time.UTC)
		row := model.AppAdmin{ID: 10, Email: "ada@example.com", CreatedAt: at}
		if _, err := r.Create(ctx, row); err != nil {
			t.Fatal(err)
		}
		row.CreatedAt = at.Add(time.Hour)
		if err := db.Save(&row).Error; err != nil {
			t.Fatal(err)
		}
		if got, _ := r.List(ctx); !got[0].CreatedAt.Equal(at) {
			t.Errorf("created_at moved to %v", got[0].CreatedAt)
		}
	})
}

// An admin deleted between the read and the stamp is not signed in.
func TestSignInLosesToADelete(t *testing.T) {
	db := sqliteDB(t)
	r, ctx := New(gormConn{db}), context.Background()
	if _, err := r.Create(ctx, model.AppAdmin{ID: 10, Email: "ada@example.com", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	fired := false
	if err := db.Callback().Query().After("gorm:query").Register("delete-behind", func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		if _, err := r.Delete(ctx, 10, time.Now()); err != nil {
			t.Error(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if id, err := r.SignIn(ctx, "ada@example.com", time.Now()); id != 0 || err != nil || !fired {
		t.Errorf("sign in = %d, %v (deleted behind it: %v); want 0", id, err, fired)
	}
}

func TestTheProviderIsOneRow(t *testing.T) {
	onBoth(t, func(t *testing.T, db *gorm.DB) {
		r, ctx := New(gormConn{db}), context.Background()
		if got, err := r.OIDC(ctx); err != nil || got != (model.AppAdminOIDC{}) {
			t.Fatalf("none saved = %+v, %v", got, err)
		}
		for _, name := range []string{"Okta", "Entra"} {
			want := model.AppAdminOIDC{ID: 1, Enabled: name == "Okta", Name: name, Issuer: "https://id.example"}
			if err := r.SaveOIDC(ctx, want); err != nil {
				t.Fatal(err)
			}
			if got, err := r.OIDC(ctx); err != nil || got != want {
				t.Errorf("got %+v, %v; want %+v", got, err, want)
			}
		}
	})
}

func TestADatabaseErrorIsReturned(t *testing.T) {
	db := open(t, sqlite.Open(filepath.Join(t.TempDir(), "empty.db")))
	r, ctx := New(gormConn{db}), context.Background()
	if _, err := r.SignIn(ctx, "a@b.c", time.Now()); err == nil {
		t.Error("sign in: no error without the table")
	}
	if _, err := r.OIDC(ctx); err == nil {
		t.Error("oidc: no error without the table")
	}
}
