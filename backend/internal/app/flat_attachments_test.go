// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

func TestClaimFlatAttachments(t *testing.T) {
	ctx := context.Background()
	errDown := errors.New("down")
	dir := t.TempDir()
	repo := mock_repo.NewMockRepository(gomock.NewController(t))

	// Nothing to record, and no folder to list, ask the database nothing.
	if err := claimFlatAttachments(ctx, repo, dir); err != nil {
		t.Error(err)
	}
	if err := claimFlatAttachments(ctx, repo, filepath.Join(dir, "missing")); err == nil {
		t.Error("a folder that cannot be listed, and no error")
	}

	if err := os.WriteFile(filepath.Join(dir, "0kGogHmaqvZ"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	repo.EXPECT().ClaimFlatAttachments(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, files []model.FlatFile) error {
		if len(files) != 1 || files[0].ID != "0kGogHmaqvZ" || files[0].Saved.IsZero() {
			t.Errorf("claimed %+v", files)
		}
		return errDown
	})
	if err := claimFlatAttachments(ctx, repo, dir); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}

	repo.EXPECT().FlatAttachmentOwner(ctx, "a").Return(int64(7), nil)
	repo.EXPECT().FlatAttachmentOwner(ctx, "b").Return(int64(7), errors.New("down"))
	owner := flatOwner(ctx, repo)
	if a, b := owner("a"), owner("b"); a != 7 || b != 0 {
		t.Errorf("owners %d and %d, want 7 and nobody", a, b)
	}
}

// A server that cannot check its older files against their accounts does not
// start.
func TestNewRefusesOlderAttachmentsItCannotList(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any folder")
	}
	cfg := testConfig(t)
	dir := cfg.Storage.StorageDir
	// Writable, so all else is made there, but not listable.
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := New(cfg); err == nil || !strings.HasPrefix(err.Error(), "check the older attachments") {
		t.Errorf("err = %v", err)
	}
}
