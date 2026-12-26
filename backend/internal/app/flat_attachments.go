// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// claimFlatAttachments records whose the attachments kept flat in dir are.
// It fails closed: what it cannot record is read and deleted by nobody, until
// a start that can.
func claimFlatAttachments(ctx context.Context, repo base.Repository, dir string) {
	found, err := storage.FlatFiles(dir)
	if err == nil && len(found) > 0 {
		files := make([]model.FlatFile, len(found))
		for i, f := range found {
			files[i] = model.FlatFile{ID: f.ID, Saved: f.Saved}
		}
		err = repo.ClaimFlatAttachments(ctx, files)
	}
	if err != nil {
		zlog.Error().Err(err).Msg("Could not check the older attachments against their accounts; they are unavailable until the next start")
	}
}

// flatOwner is the account a flat attachment is, 0 when that cannot be read.
func flatOwner(ctx context.Context, repo base.Repository) func(string) int64 {
	return func(id string) int64 {
		owner, err := repo.FlatAttachmentOwner(ctx, id)
		if err != nil {
			zlog.Error().Err(err).Msg("Could not read whose an older attachment is")
			return 0
		}
		return owner
	}
}
