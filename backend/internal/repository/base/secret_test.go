// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func secretDB(t *testing.T) (*gorm.DB, Repository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&model.Secret{}, &model.SecretRequest{}, &model.HookRegistration{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db, New(&mockDB{db: db})
}

func TestSecrets_CreateReadRotateDelete(t *testing.T) {
	_, repo := secretDB(t)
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
	_, repo := secretDB(t)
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
