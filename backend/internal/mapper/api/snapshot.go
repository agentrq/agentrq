// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// The resources an add-on's event is about, as Host.Snapshot gives them: as
// the REST API returns them, without what is large, secret or someone else's.

// FromTaskEntityToSnapshotView is a task without its conversation, which the
// event of a message carries on its own.
func FromTaskEntityToSnapshotView(t entity.Task) view.Task {
	t.Messages, t.ToolCalls = nil, nil
	return FromEntityTaskToView(t)
}

// FromWorkspaceEntityToSnapshotView is a workspace without its icon, an
// image, and its MCP URL, which is the agent's.
func FromWorkspaceEntityToSnapshotView(w entity.Workspace) view.Workspace {
	v := fromEntityWorkspaceToView(w, "")
	v.Icon = ""
	return v
}

// FromMessageEntityToSnapshotView is a task's message.
func FromMessageEntityToSnapshotView(m entity.Message) view.Message {
	m.ClientKey, m.WaitsForAgent, m.NotDelivered = "", false, false // between the page and the server
	return fromEntityMessagesToView([]entity.Message{m})[0]
}

// FromPanoDocEntityToSnapshotView is a Pano doc's row, without the markdown,
// which a reader fetches.
func FromPanoDocEntityToSnapshotView(d entity.PanoDoc) view.PanoDoc {
	d.Markdown = ""
	return fromEntityPanoDocToView(d)
}
