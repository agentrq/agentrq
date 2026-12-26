// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// FromSiteShareModelToSiteShareEntity reads a stored share. A JSON column
// that does not parse is left empty.
func FromSiteShareModelToSiteShareEntity(m model.SiteShare) entity.SiteShare {
	e := entity.SiteShare{
		UserID: m.UserID, WorkspaceID: m.WorkspaceID, ForkWorkspaceID: m.ForkWorkspaceID, Origin: m.Origin,
		BrowserID: m.BrowserID, InstanceID: m.InstanceID, LastURL: m.LastURL,
	}
	_ = json.Unmarshal([]byte(m.Tools), &e.Tools)
	_ = json.Unmarshal([]byte(m.AlwaysAllow), &e.AlwaysAllow)
	return e
}

// FromSiteShareEntityToSiteShareModel is the row a share is written as, under
// id: its tools as announced, none of them always allowed.
func FromSiteShareEntityToSiteShareModel(id int64, e entity.SiteShare) model.SiteShare {
	tools := e.Tools
	if tools == nil {
		tools = []entity.SiteTool{}
	}
	b, _ := json.Marshal(tools)
	return model.SiteShare{
		ID:              id,
		UserID:          e.UserID,
		WorkspaceID:     e.WorkspaceID,
		ForkWorkspaceID: e.ForkWorkspaceID,
		Origin:          e.Origin,
		BrowserID:       e.BrowserID,
		InstanceID:      e.InstanceID,
		LastURL:         e.LastURL,
		Tools:           string(b),
		AlwaysAllow:     "[]",
	}
}

// FromSiteBrowserEntityToSiteBrowserModel names one connection of a browser.
func FromSiteBrowserEntityToSiteBrowserModel(e entity.SiteBrowser) model.SiteBrowser {
	return model.SiteBrowser{UserID: e.UserID, BrowserID: e.BrowserID, ConnectionID: e.ConnectionID}
}
