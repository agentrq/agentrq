// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// deleteNamedFiles removes the files that rows just deleted named and that no
// task names any more. A scheduled run names its schedule's files, so those
// stay while the schedule or one of its runs does, and go with the last.
// contentID is the workspace the deleted rows kept their files under.
//
// The rows are gone and committed before this reads what is left: of two
// deletions that name one file, the later one sees the earlier and removes it.
func (c *controller) deleteNamedFiles(ctx context.Context, userID, contentID int64, gone []entity.TaskFile) {
	if len(gone) == 0 {
		return
	}
	// The rows are gone for good: a caller that hung up leaves no files.
	ctx = context.WithoutCancel(ctx)
	var owners []int64
	for _, f := range gone {
		owners = append(owners, modelMapper.FromTaskFileEntityToStorageAttachmentRef(f).Owners()...)
	}
	slices.Sort(owners)
	keepers, err := c.repository.ListFileKeepers(ctx, userID, slices.Compact(owners))
	if err != nil {
		zlog.Warn().Err(err).Int64("workspaceID", contentID).Msg("could not read what still names the deleted files: they stay")
		return
	}
	type file struct {
		owner int64
		id    string
	}
	named := map[file]bool{}
	for _, f := range modelMapper.FromTaskAttachmentModelsToTaskFileEntities(keepers) {
		for _, owner := range modelMapper.FromTaskFileEntityToStorageAttachmentRef(f).Owners() {
			named[file{owner, f.ID}] = true
		}
	}

	ids := c.fileIDs(ctx, userID, contentID)
	for _, f := range gone {
		ref := modelMapper.FromTaskFileEntityToStorageAttachmentRef(f)
		if !slices.ContainsFunc(ref.Owners(), func(o int64) bool { return named[file{o, f.ID}] }) {
			storage.DeleteAttachmentRef(c.storage, userID, ids, ref)
		}
	}
}
