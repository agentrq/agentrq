// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"strings"
	"testing"
	"time"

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

// The parts sign-up counts seats from: the accounts, the addresses team
// invitations hold, and which of those have an account.
func TestLicenseSeatParts(t *testing.T) {
	r, db := licenseRepo(t, &model.User{}, &model.TeamInvitation{})
	ctx, now := context.Background(), time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	for _, u := range []model.User{{ID: 1, Email: "Ada@Example.com"}, {ID: 2, Email: "bo@example.com"}} {
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
	}
	accepted, revoked := now, now
	for i, inv := range []model.TeamInvitation{
		{TeamID: 1, Email: "new@example.com", ExpiresAt: now.Add(time.Hour)},
		{TeamID: 2, Email: "new@example.com", ExpiresAt: now.Add(time.Hour)}, // the same address: one seat
		{TeamID: 1, Email: "ada@example.com", ExpiresAt: now.Add(time.Hour)}, // has an account
		{TeamID: 1, Email: "gone@example.com", ExpiresAt: now.Add(-time.Hour)},
		{TeamID: 1, Email: "in@example.com", ExpiresAt: now.Add(time.Hour), AcceptedAt: &accepted},
		{TeamID: 1, Email: "no@example.com", ExpiresAt: now.Add(time.Hour), RevokedAt: &revoked},
	} {
		inv.ID, inv.TokenHash = int64(i+1), string(rune('a'+i))
		if err := db.Create(&inv).Error; err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.(*repository).countUsers(ctx); err != nil || n != 2 {
		t.Fatalf("countUsers = %d, %v", n, err)
	}
	// Each open invitation's address once: not one expired, accepted or
	// revoked.
	emails, err := r.InvitedEmails(ctx, now)
	if err != nil || strings.Join(emails, ",") != "ada@example.com,new@example.com" {
		t.Fatalf("InvitedEmails = %q, %v", emails, err)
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
	r, _ = licenseRepo(t, &model.User{})
	if _, err := r.InvitedEmails(ctx, time.Now()); err == nil {
		t.Fatal("no invitations table")
	}
}
