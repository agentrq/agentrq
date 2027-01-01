// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package flatfiles records whose the attachments of older releases are, which
// were kept flat in the storage dir.
package flatfiles

import (
	"context"
	"fmt"

	zlog "github.com/rs/zerolog/log"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// Claim records whose the attachments kept flat in dir are. A server that
// cannot does not start: an account deleted meanwhile would leave its files
// behind for good.
func Claim(ctx context.Context, repo base.Repository, dir string) error {
	found, err := storage.FlatFiles(dir)
	if err == nil && len(found) > 0 {
		err = repo.ClaimFlatAttachments(ctx, mapper.FromStorageFlatFilesToModels(found))
	}
	if err != nil {
		return fmt.Errorf("check the older attachments against their accounts: %w", err)
	}
	return nil
}

// Owner is the account a flat attachment is, 0 when that cannot be read.
func Owner(ctx context.Context, repo base.Repository) func(string) int64 {
	return func(id string) int64 {
		owner, err := repo.FlatAttachmentOwner(ctx, id)
		if err != nil {
			zlog.Error().Err(err).Msg("Could not read whose an older attachment is")
			return 0
		}
		return owner
	}
}

// Merged are the workspaces merged into one, none when that cannot be read.
func Merged(ctx context.Context, repo base.Repository) func(int64) []int64 {
	return func(workspaceID int64) []int64 {
		ids, err := repo.MergedWorkspaceIDs(ctx, 0, workspaceID)
		if err != nil {
			zlog.Error().Err(err).Msg("Could not read which workspaces were merged into one")
		}
		return ids
	}
}
