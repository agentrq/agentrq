// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var secretTables = []any{&model.Secret{}, &model.SecretRequest{}, &model.HookRegistration{}}

// secretRepos is a repository on SQLite, and on Postgres too when
// AGENTRQ_TEST_POSTGRES_DSN names a throwaway database: the upsert and the
// claim are dialect SQL.
func secretRepos(t *testing.T) map[string]Repository {
	t.Helper()
	open := func(d gorm.Dialector) Repository {
		db, err := gorm.Open(d, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		t.Cleanup(func() {
			if sqlDB, err := db.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		if err := db.Migrator().DropTable(secretTables...); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrate(secretTables...); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		return New(&mockDB{db: db})
	}
	repos := map[string]Repository{"sqlite": open(sqlite.Open("file::memory:"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		repos["postgres"] = open(postgres.Open(dsn))
	}
	return repos
}

func TestSecrets_CreateReadRotateDelete(t *testing.T) {
	for name, repo := range secretRepos(t) {
		t.Run(name, func(t *testing.T) { testSecretsCreateReadRotateDelete(t, repo) })
	}
}

func testSecretsCreateReadRotateDelete(t *testing.T, repo Repository) {
	ctx := context.Background()
	for _, s := range []model.Secret{
		{ID: 1, UserID: memUserID, Name: "ZED", Value: "n:z"},
		{ID: 2, UserID: memUserID, Name: "ALPHA", Value: "n:a"},
		{ID: 3, UserID: memOtherUserID, Name: "ALPHA", Value: "n:o"},
	} {
		if err := repo.CreateSecret(ctx, s); err != nil {
			t.Fatalf("CreateSecret(%s) = %v", s.Name, err)
		}
	}
	if err := repo.CreateSecret(ctx, model.Secret{ID: 4, UserID: memUserID, Name: "ALPHA", Value: "n:x"}); !errors.Is(err, ErrSecretExists) {
		t.Fatalf("a second ALPHA = %v, want ErrSecretExists", err)
	}

	got, err := repo.ListSecrets(ctx, memUserID)
	if err != nil || len(got) != 2 || got[0].Name != "ALPHA" || got[1].Name != "ZED" {
		t.Fatalf("ListSecrets = %+v, %v; want ALPHA, ZED", got, err)
	}
	if n, err := repo.CountSecrets(ctx, memUserID); err != nil || n != 2 {
		t.Fatalf("CountSecrets = %d, %v; want 2", n, err)
	}
	if s, err := repo.GetSecret(ctx, 2, memUserID); err != nil || s.Value != "n:a" {
		t.Fatalf("GetSecret = %+v, %v", s, err)
	}
	if _, err := repo.GetSecret(ctx, 3, memUserID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account's secret = %v, want ErrNotFound", err)
	}
	if s, err := repo.GetSecretByName(ctx, memOtherUserID, "ALPHA"); err != nil || s.ID != 3 {
		t.Fatalf("GetSecretByName = %+v, %v", s, err)
	}
	if _, err := repo.GetSecretByName(ctx, memUserID, "NONE"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSecretByName(NONE) = %v, want ErrNotFound", err)
	}
	if got, err := repo.ListSecretsByName(ctx, memUserID, []string{"ZED", "NONE"}); err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("ListSecretsByName = %+v, %v", got, err)
	}
	if got, err := repo.ListSecretsByName(ctx, memUserID, nil); err != nil || len(got) != 0 {
		t.Fatalf("ListSecretsByName(nil) = %+v, %v", got, err)
	}

	if err := repo.SetSecretValue(ctx, 2, memUserID, "n:b"); err != nil {
		t.Fatalf("SetSecretValue = %v", err)
	}
	if s, _ := repo.GetSecret(ctx, 2, memUserID); s.Value != "n:b" {
		t.Fatalf("value after rotate = %q", s.Value)
	}
	if err := repo.SetSecretValue(ctx, 3, memUserID, "n:b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rotating another account's = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteSecret(ctx, 3, memUserID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting another account's = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteSecret(ctx, 2, memUserID); err != nil {
		t.Fatalf("DeleteSecret = %v", err)
	}
	if n, _ := repo.CountSecrets(ctx, memUserID); n != 1 {
		t.Fatalf("count after delete = %d, want 1", n)
	}
}

func TestSecretRequests_OpenOnlyToTheirAccountUntilUsedOrExpired(t *testing.T) {
	for name, repo := range secretRepos(t) {
		t.Run(name, func(t *testing.T) { testSecretRequestsOpen(t, repo) })
	}
}

func testSecretRequestsOpen(t *testing.T, repo Repository) {
	ctx := context.Background()
	now := time.Now()
	req := model.SecretRequest{ID: 1, TokenHash: "h1", UserID: memUserID, WorkspaceID: memWorkspaceID, TaskID: 9,
		Name: "KEY", Message: "for PagerDuty", ElicitationID: "e1", ExpiresAt: now.Add(time.Minute)}
	if err := repo.CreateSecretRequest(ctx, req); err != nil {
		t.Fatalf("CreateSecretRequest = %v", err)
	}
	old := req
	old.ID, old.TokenHash, old.ExpiresAt = 2, "h2", now.Add(-time.Minute)
	if err := repo.CreateSecretRequest(ctx, old); err != nil {
		t.Fatalf("CreateSecretRequest(old) = %v", err)
	}

	if got, err := repo.GetSecretRequest(ctx, "h1", memUserID, now); err != nil || got.Name != "KEY" {
		t.Fatalf("GetSecretRequest = %+v, %v", got, err)
	}
	for name, try := range map[string]func() error{
		"another account": func() error { _, err := repo.GetSecretRequest(ctx, "h1", memOtherUserID, now); return err },
		"expired":         func() error { _, err := repo.GetSecretRequest(ctx, "h2", memUserID, now); return err },
		"unknown":         func() error { _, err := repo.GetSecretRequest(ctx, "nope", memUserID, now); return err },
		"use expired":     func() error { return repo.UseSecretRequest(ctx, 2, memUserID, now) },
		"use another's":   func() error { return repo.UseSecretRequest(ctx, 1, memOtherUserID, now) },
	} {
		if err := try(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s = %v, want ErrNotFound", name, err)
		}
	}

	if err := repo.UseSecretRequest(ctx, 1, memUserID, now); err != nil {
		t.Fatalf("UseSecretRequest = %v", err)
	}
	if err := repo.UseSecretRequest(ctx, 1, memUserID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a second use = %v, want ErrNotFound", err)
	}
	if _, err := repo.GetSecretRequest(ctx, "h1", memUserID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a used request = %v, want ErrNotFound", err)
	}

	if err := repo.DeleteSecretRequestsBefore(ctx, now); err != nil {
		t.Fatalf("DeleteSecretRequestsBefore = %v", err)
	}
	var left []model.SecretRequest
	if err := repo.(*repository).conn(ctx).Find(&left).Error; err != nil || len(left) != 1 || left[0].ID != 1 {
		t.Fatalf("rows left = %+v, %v; want only the unexpired one", left, err)
	}
}

// An answer claims its request and keeps its value together: a second
// answer, another account's, or an expired request's changes nothing, and a
// failed save leaves the request open.
func TestAnswerSecretRequest_ClaimsAndSavesTogether(t *testing.T) {
	for name, repo := range secretRepos(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Now()
			for _, req := range []model.SecretRequest{
				{ID: 1, TokenHash: "h1", UserID: memUserID, WorkspaceID: memWorkspaceID, TaskID: 9, Name: "KEY", ElicitationID: "e1", ExpiresAt: now.Add(time.Minute)},
				{ID: 2, TokenHash: "h2", UserID: memUserID, WorkspaceID: memWorkspaceID, TaskID: 9, Name: "KEY", ElicitationID: "e2", ExpiresAt: now.Add(time.Minute)},
				{ID: 3, TokenHash: "h3", UserID: memUserID, WorkspaceID: memWorkspaceID, TaskID: 9, Name: "KEY", ElicitationID: "e3", ExpiresAt: now.Add(-time.Minute)},
			} {
				if err := repo.CreateSecretRequest(ctx, req); err != nil {
					t.Fatal(err)
				}
			}
			// A save that fails, here on a taken id, spends nothing.
			if err := repo.CreateSecret(ctx, model.Secret{ID: 50, UserID: memOtherUserID, Name: "TAKEN", Value: "n:t"}); err != nil {
				t.Fatal(err)
			}
			if err := repo.AnswerSecretRequest(ctx, 1, now, model.Secret{ID: 50, UserID: memUserID, Name: "KEY", Value: "n:1"}); err == nil {
				t.Fatal("a save that cannot be kept succeeded")
			}
			if _, err := repo.GetSecretRequest(ctx, "h1", memUserID, now); err != nil {
				t.Fatalf("the request after a failed save = %v, want it open", err)
			}

			if err := repo.AnswerSecretRequest(ctx, 1, now, model.Secret{ID: 10, UserID: memUserID, Name: "KEY", Value: "n:1"}); err != nil {
				t.Fatalf("AnswerSecretRequest = %v", err)
			}
			for what, err := range map[string]error{
				"used again":        repo.AnswerSecretRequest(ctx, 1, now, model.Secret{ID: 11, UserID: memUserID, Name: "KEY", Value: "n:x"}),
				"expired":           repo.AnswerSecretRequest(ctx, 3, now, model.Secret{ID: 12, UserID: memUserID, Name: "KEY", Value: "n:x"}),
				"another account's": repo.AnswerSecretRequest(ctx, 2, now, model.Secret{ID: 13, UserID: memOtherUserID, Name: "KEY", Value: "n:x"}),
			} {
				if !errors.Is(err, ErrNotFound) {
					t.Errorf("%s = %v, want ErrNotFound", what, err)
				}
			}
			if s, err := repo.GetSecretByName(ctx, memUserID, "KEY"); err != nil || s.ID != 10 || s.Value != "n:1" {
				t.Fatalf("kept = %+v, %v", s, err)
			}
			if _, err := repo.GetSecretByName(ctx, memOtherUserID, "KEY"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("another account's answer kept a secret: %v", err)
			}

			// A second request for a name kept replaces its value, in place.
			if err := repo.AnswerSecretRequest(ctx, 2, now, model.Secret{ID: 14, UserID: memUserID, Name: "KEY", Value: "n:2"}); err != nil {
				t.Fatalf("AnswerSecretRequest(2) = %v", err)
			}
			if s, _ := repo.GetSecretByName(ctx, memUserID, "KEY"); s.ID != 10 || s.Value != "n:2" {
				t.Fatalf("after a second answer = %+v", s)
			}
			if n, _ := repo.CountSecrets(ctx, memUserID); n != 1 {
				t.Fatalf("count = %d, want 1", n)
			}
		})
	}
}

func TestAnswerSecretRequest_AClaimThatFails(t *testing.T) {
	for name, repo := range secretRepos(t) {
		t.Run(name, func(t *testing.T) {
			if err := repo.(*repository).conn(context.Background()).Migrator().DropTable(&model.SecretRequest{}); err != nil {
				t.Fatal(err)
			}
			err := repo.AnswerSecretRequest(context.Background(), 1, time.Now(), model.Secret{ID: 1, UserID: memUserID, Name: "KEY", Value: "n:v"})
			if err == nil || errors.Is(err, ErrNotFound) {
				t.Fatalf("a claim on a missing table = %v", err)
			}
		})
	}
}
