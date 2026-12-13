// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// PanoDocEntity is a Pano doc's row as the API's entity, without its
// markdown, files and comments: what an add-on's event about it carries.
func PanoDocEntity(d model.PanoDoc) entity.PanoDoc { return fromModelPanoDoc(d) }

// SessionEntity is a session as the REST API returns it, for an add-on's
// event about it.
func SessionEntity(s model.Session) entity.SessionView { return toSessionView(s) }
