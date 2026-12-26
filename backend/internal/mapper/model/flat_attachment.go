// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// FromStorageFlatFilesToModels are the flat files found in the storage dir, as
// the repository records them.
func FromStorageFlatFilesToModels(found []storage.FlatFile) []model.FlatFile {
	files := make([]model.FlatFile, len(found))
	for i, f := range found {
		files[i] = model.FlatFile{ID: f.ID, Saved: f.Saved}
	}
	return files
}
