// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// deleteNamedFiles removes the files that rows just deleted named and that no
// task or message names any more. A scheduled run names its schedule's files,
// so those stay while the schedule or one of its runs does, and go with the
// last. contentID is the workspace the deleted rows kept their files under.
//
// The rows are gone and committed before this reads what is left: of two
// deletions that name one file, the later one sees the earlier and removes it.
func (c *controller) deleteNamedFiles(ctx context.Context, userID, contentID int64, gone []entity.TaskFile) {
	if len(gone) == 0 {
		return
	}
	// The rows are gone for good: a caller that hung up leaves no files.
	ctx = context.WithoutCancel(ctx)
	// The likeliest to name a file first, so a schedule still there spares
	// reading all its runs.
	for _, namers := range []func(owners []int64) ([]model.TaskAttachment, error){
		func(owners []int64) ([]model.TaskAttachment, error) {
			return c.repository.ListTaskFiles(ctx, userID, owners)
		},
		func(owners []int64) ([]model.TaskAttachment, error) {
			return c.repository.ListRunFiles(ctx, userID, owners)
		},
		func([]int64) ([]model.TaskAttachment, error) {
			return c.repository.ListStrandedRunFiles(ctx, userID)
		},
		// Any task of the account may name a file kept flat, by its id alone.
		func([]int64) ([]model.TaskAttachment, error) {
			if !slices.ContainsFunc(gone, func(f entity.TaskFile) bool { return storage.OwnsFlat(c.storage, userID, f.ID) }) {
				return nil, nil
			}
			return c.repository.ListAccountFiles(ctx, userID)
		},
	} {
		named, err := namers(fileOwners(gone))
		if err != nil {
			zlog.Warn().Err(err).Int64("workspaceID", contentID).Msg("could not read what still names the deleted files: they stay")
			return
		}
		if gone = unnamed(gone, modelMapper.FromTaskAttachmentModelsToTaskFileEntities(named)); len(gone) == 0 {
			return
		}
	}

	ids := c.fileIDs(ctx, userID, contentID)
	for _, f := range gone {
		storage.DeleteAttachmentRef(c.storage, userID, ids, modelMapper.FromTaskFileEntityToStorageAttachmentRef(f))
	}
}

// fileOwners are the tasks files may be kept under, each once.
func fileOwners(files []entity.TaskFile) []int64 {
	var owners []int64
	for _, f := range files {
		owners = append(owners, modelMapper.FromTaskFileEntityToStorageAttachmentRef(f).Owners()...)
	}
	slices.Sort(owners)
	return slices.Compact(owners)
}

// unnamed are the files of gone that named has none of, by id alone: a file
// too many is only untidy.
func unnamed(gone, named []entity.TaskFile) []entity.TaskFile {
	ids := make(map[string]bool, len(named))
	for _, f := range named {
		ids[f.ID] = true
	}
	return slices.DeleteFunc(gone, func(f entity.TaskFile) bool { return ids[f.ID] })
}
