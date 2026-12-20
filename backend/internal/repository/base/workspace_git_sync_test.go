// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestWorkspaceGitSyncs(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.WorkspaceGitSync{}, &model.TeamWorkspaceGitSync{}, &model.WorkspaceShare{}, &model.TeamMember{}); err != nil {
		t.Fatal(err)
	}
	repo := New(&mockDB{db: db})
	ctx := context.Background()
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)

	if _, err := repo.GetWorkspaceGitSync(ctx, 1, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("none yet: %v", err)
	}
	if err := repo.SaveWorkspaceGitSync(ctx, model.WorkspaceGitSync{ID: 1, UserID: 1, WorkspaceID: 10, Provider: "github", Repo: "o/r", Branch: "agentrq"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveWorkspaceGitSync(ctx, model.WorkspaceGitSync{ID: 2, UserID: 2, WorkspaceID: 20, Provider: "gitlab", Repo: "g/p", Branch: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordWorkspaceGitSync(ctx, model.WorkspaceGitSync{ID: 1, Digest: "d", LastSyncedAt: &at, LastCommit: "c", LastURL: "u"}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetWorkspaceGitSync(ctx, 1, 10)
	if err != nil || got.Digest != "d" || got.LastCommit != "c" || got.LastURL != "u" || got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(at) {
		t.Fatalf("after a push: %+v, %v", got, err)
	}
	// Another account cannot read it.
	if _, err := repo.GetWorkspaceGitSync(ctx, 2, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account's: %v", err)
	}

	// A new target keeps the row and forgets the last push.
	if err := repo.SaveWorkspaceGitSync(ctx, model.WorkspaceGitSync{ID: 3, UserID: 1, WorkspaceID: 10, Provider: "gitlab", Repo: "g/q", Branch: "sync"}); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetWorkspaceGitSync(ctx, 1, 10)
	if err != nil || got.ID != 1 || got.Provider != "gitlab" || got.Repo != "g/q" || got.Branch != "sync" || got.Digest != "" || got.LastSyncedAt != nil || got.LastCommit != "" {
		t.Fatalf("after a new target: %+v, %v", got, err)
	}

	all, err := repo.ListWorkspaceGitSyncs(ctx, 1, nil)
	if err != nil || len(all) != 1 || all[0].ID != 1 {
		t.Fatalf("list: %+v, %v", all, err)
	}
	// A teammate's change reaches the sync of a workspace shared with the
	// team; one outside it does not.
	for _, row := range []any{
		&model.TeamMember{ID: 1, TeamID: 5, UserID: 1}, &model.TeamMember{ID: 2, TeamID: 5, UserID: 3},
		&model.WorkspaceShare{ID: 1, TeamID: 5, WorkspaceID: 10, UserID: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for user, want := range map[int64]string{3: "[10]", 1: "[10]", 4: "[]"} {
		if ids, err := repo.ListTeamSharedWorkspaces(ctx, user); err != nil || fmt.Sprint(ids) != want {
			t.Fatalf("workspaces shared with %d's teams: %v, %v; want %s", user, ids, err, want)
		}
	}
	if all, err := repo.ListWorkspaceGitSyncs(ctx, 3, []int64{10}); err != nil || len(all) != 1 || all[0].ID != 1 {
		t.Fatalf("a teammate's: %+v, %v", all, err)
	}
	if all, err := repo.ListWorkspaceGitSyncs(ctx, 4, nil); err != nil || len(all) != 0 {
		t.Fatalf("an outsider's: %+v, %v", all, err)
	}

	// Only a sync whose last push failed is tried again after a restart.
	if err := repo.RecordWorkspaceGitSync(ctx, model.WorkspaceGitSync{ID: 2, LastError: "rate limited"}); err != nil {
		t.Fatal(err)
	}
	if ids, err := repo.ListFailedGitSyncAccounts(ctx); err != nil || len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("failed: %v, %v", ids, err)
	}

	if err := repo.DeleteWorkspaceGitSync(ctx, 1, 10); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteWorkspaceGitSync(ctx, 1, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a second delete: %v", err)
	}

	sqlDB, _ := db.DB()
	sqlDB.Close()
	if _, err := repo.GetWorkspaceGitSync(ctx, 2, 20); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("get on a closed database: %v", err)
	}
	if err := repo.DeleteWorkspaceGitSync(ctx, 2, 20); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("delete on a closed database: %v", err)
	}
}
