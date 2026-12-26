// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromDocVersionModelsToEntities are the docs' versions, as the controller
// compares them.
func FromDocVersionModelsToEntities(ms []model.DocVersion) []entity.DocVersion {
	versions := make([]entity.DocVersion, len(ms))
	for i, m := range ms {
		versions[i] = entity.DocVersion{ID: m.ID, Version: m.Version, Comments: m.Comments}
	}
	return versions
}

// FromShownFileModelsToEntities are the files docs show, as the controller
// decides on their tasks.
func FromShownFileModelsToEntities(ms []model.ShownFile) []entity.ShownFile {
	files := make([]entity.ShownFile, len(ms))
	for i, m := range ms {
		files[i] = entity.ShownFile{DocID: m.DocID, TaskID: m.TaskID, ID: m.ID}
	}
	return files
}
