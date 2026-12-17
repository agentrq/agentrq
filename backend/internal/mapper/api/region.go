// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromRegionEntitiesToViews is never nil, so a page can read it as a list.
// appURL is the web app's address in a region.
func FromRegionEntitiesToViews(es []entity.Region, appURL func(id string) string) []view.Region {
	out := make([]view.Region, len(es))
	for i, e := range es {
		out[i] = FromRegionEntityToView(e, appURL)
	}
	return out
}

// FromRegionEntityToView is one region, with appURL its web app's address.
func FromRegionEntityToView(e entity.Region, appURL func(id string) string) view.Region {
	return view.Region{ID: e.ID, Name: e.Name, AppURL: appURL(e.ID)}
}
