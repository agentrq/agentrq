// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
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
	c.deleteFilesUnder(ctx, userID, contentID, func() []int64 { return c.fileIDs(context.WithoutCancel(ctx), userID, contentID) }, gone)
}

// deleteFilesUnder is deleteNamedFiles of files kept under one of ids, which is
// asked only once a file is to go.
func (c *controller) deleteFilesUnder(ctx context.Context, userID, contentID int64, ids func() []int64, gone []entity.TaskFile) {
	if len(gone) == 0 {
		return
	}
	// The rows are gone for good: a caller that hung up leaves no files.
	ctx = context.WithoutCancel(ctx)
	// Asked once: a read that failed says no, and leaves the file.
	flat := map[string]bool{}
	for _, f := range gone {
		flat[f.ID] = storage.OwnsFlat(c.storage, userID, f.ID)
	}
	// The likeliest to name a file first, so a schedule still there spares
	// reading all its runs.
	for _, namers := range []func(owners []int64) ([]entity.TaskFile, error){
		func(owners []int64) ([]entity.TaskFile, error) {
			files, err := c.repository.ListTaskFiles(ctx, base.AnyAccount, owners)
			return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
		},
		func(owners []int64) ([]entity.TaskFile, error) {
			files, err := c.repository.ListRunFiles(ctx, base.AnyAccount, owners)
			return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
		},
		func([]int64) ([]entity.TaskFile, error) {
			files, err := c.repository.ListStrandedRunFiles(ctx, userID)
			return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
		},
		// Any task of the account may name a file kept flat, by its id alone.
		func([]int64) ([]entity.TaskFile, error) {
			if !slices.ContainsFunc(gone, func(f entity.TaskFile) bool { return flat[f.ID] }) {
				return nil, nil
			}
			files, err := c.repository.ListAccountFiles(ctx, userID)
			return modelMapper.FromTaskAttachmentModelsToTaskFileEntities(files), err
		},
	} {
		named, err := namers(fileOwners(gone))
		if err != nil {
			zlog.Warn().Err(err).Int64("workspaceID", contentID).Msg("could not read what still names the deleted files: they stay")
			return
		}
		if gone = unnamed(gone, named); len(gone) == 0 {
			return
		}
	}

	under := ids()
	for _, f := range gone {
		storage.DeleteAttachmentRef(c.storage, under, modelMapper.FromTaskFileEntityToStorageAttachmentRef(f), flat[f.ID])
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
