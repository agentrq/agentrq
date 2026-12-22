// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func licenseRepo(t *testing.T, models ...any) (Repository, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return New(&mockDB{db: db}), db
}

// The parts sign-up counts seats from: the accounts, and which of the
// addresses an add-on holds seats for (Teams' invitations) have an account.
func TestLicenseSeatParts(t *testing.T) {
	r, db := licenseRepo(t, &model.User{})
	ctx := context.Background()
	for _, u := range []model.User{{ID: 1, Email: "Ada@Example.com"}, {ID: 2, Email: "bo@example.com"}} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.(*repository).countUsers(ctx); err != nil || n != 2 {
		t.Fatalf("countUsers = %d, %v", n, err)
	}
	// An account matches ignoring case, and once.
	if n, err := r.CountAccountsWithEmails(ctx, []string{"ada@example.com", "new@example.com", "bo@example.com"}); err != nil || n != 2 {
		t.Fatalf("CountAccountsWithEmails = %d, %v; want 2", n, err)
	}
	if n, err := r.CountAccountsWithEmails(ctx, nil); err != nil || n != 0 {
		t.Fatalf("no addresses: %d, %v", n, err)
	}
}

func TestLicenseSeatPartsPassOnAFailure(t *testing.T) {
	ctx := context.Background()
	r, _ := licenseRepo(t)
	if _, err := r.(*repository).countUsers(ctx); err == nil {
		t.Fatal("countUsers without a users table")
	}
	if _, err := r.CountAccountsWithEmails(ctx, []string{"a@example.com"}); err == nil {
		t.Fatal("no users table")
	}
	r, db := licenseRepo(t)
	if err := db.Exec("CREATE TABLE users (id INTEGER PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := r.CountAccountsWithEmails(ctx, []string{"a@example.com"}); err == nil {
		t.Fatal("no email column")
	}
}
