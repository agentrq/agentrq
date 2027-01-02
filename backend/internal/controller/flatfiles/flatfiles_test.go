// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package flatfiles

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

func TestClaim(t *testing.T) {
	ctx := context.Background()
	errDown := errors.New("down")
	dir := t.TempDir()
	repo := mock_repo.NewMockRepository(gomock.NewController(t))

	// Nothing to record, and no folder to list, ask the database nothing.
	if err := Claim(ctx, repo, dir); err != nil {
		t.Error(err)
	}
	if err := Claim(ctx, repo, filepath.Join(dir, "missing")); err == nil {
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
	if err := Claim(ctx, repo, dir); !errors.Is(err, errDown) {
		t.Errorf("err = %v", err)
	}

	repo.EXPECT().FlatAttachmentOwner(ctx, "a").Return(int64(7), nil)
	repo.EXPECT().FlatAttachmentOwner(ctx, "b").Return(int64(7), errors.New("down"))
	owner := Owner(ctx, repo)
	if a, b := owner("a"), owner("b"); a != 7 || b != 0 {
		t.Errorf("owners %d and %d, want 7 and nobody", a, b)
	}

	repo.EXPECT().MergedWorkspaceIDs(ctx, int64(1)).Return([]int64{2}, nil)
	repo.EXPECT().MergedWorkspaceIDs(ctx, int64(3)).Return(nil, errDown)
	merged := Merged(ctx, repo)
	if a, b := merged(1), merged(3); len(a) != 1 || a[0] != 2 || b != nil {
		t.Errorf("merged %v and %v, want 2 and none", a, b)
	}
}
