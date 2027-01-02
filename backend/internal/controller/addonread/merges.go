// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addonread

import (
	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// FromEntityMergesToAddOn are the merges of an account's move as an add-on
// reads them, and FromAddOnMergesToEntities those it gives back.
func FromEntityMergesToAddOn(merges []entity.WorkspaceMerge) []addon.WorkspaceMerge {
	out := make([]addon.WorkspaceMerge, len(merges))
	for i, m := range merges {
		out[i] = addon.WorkspaceMerge(m)
	}
	return out
}

func FromAddOnMergesToEntities(merges []addon.WorkspaceMerge) []entity.WorkspaceMerge {
	out := make([]entity.WorkspaceMerge, len(merges))
	for i, m := range merges {
		out[i] = entity.WorkspaceMerge(m)
	}
	return out
}
