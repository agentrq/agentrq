// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// FromTaskAttachmentModelsToTaskFileEntities are the files the repository read
// off deleted or remaining rows, as the controller decides on them.
func FromTaskAttachmentModelsToTaskFileEntities(ms []model.TaskAttachment) []entity.TaskFile {
	files := make([]entity.TaskFile, len(ms))
	for i, m := range ms {
		files[i] = entity.TaskFile{TaskID: m.TaskID, ParentID: m.ParentID, ID: m.ID, URL: m.URL}
	}
	return files
}

// FromTaskFileEntityToStorageAttachmentRef is the file as the store finds it.
func FromTaskFileEntityToStorageAttachmentRef(e entity.TaskFile) storage.AttachmentRef {
	return storage.AttachmentRef{TaskID: e.TaskID, ParentID: e.ParentID, ID: e.ID, Link: e.URL}
}
