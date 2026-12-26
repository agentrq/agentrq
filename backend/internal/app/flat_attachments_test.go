// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/golang/mock/gomock"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
)

func TestClaimFlatAttachments(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	repo := mock_repo.NewMockRepository(gomock.NewController(t))

	// Nothing to record, and no folder to list, ask the database nothing.
	claimFlatAttachments(ctx, repo, dir)
	claimFlatAttachments(ctx, repo, filepath.Join(dir, "missing"))

	if err := os.WriteFile(filepath.Join(dir, "0kGogHmaqvZ"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	repo.EXPECT().ClaimFlatAttachments(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, files []model.FlatFile) error {
		if len(files) != 1 || files[0].ID != "0kGogHmaqvZ" || files[0].Saved.IsZero() {
			t.Errorf("claimed %+v", files)
		}
		return errors.New("down")
	})
	claimFlatAttachments(ctx, repo, dir)

	repo.EXPECT().FlatAttachmentOwner(ctx, "a").Return(int64(7), nil)
	repo.EXPECT().FlatAttachmentOwner(ctx, "b").Return(int64(7), errors.New("down"))
	owner := flatOwner(ctx, repo)
	if a, b := owner("a"), owner("b"); a != 7 || b != 0 {
		t.Errorf("owners %d and %d, want 7 and nobody", a, b)
	}
}
