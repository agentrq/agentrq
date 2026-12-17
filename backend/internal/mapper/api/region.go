// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromRegionEntitiesToViews is never nil, so a page can read it as a list.
func FromRegionEntitiesToViews(es []entity.Region) []view.Region {
	out := make([]view.Region, len(es))
	for i, e := range es {
		out[i] = view.Region{ID: e.ID, Name: e.Name}
	}
	return out
}
