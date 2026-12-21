// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

// AccountImport counts what an account import brings in, or would: the
// workspaces it adds (the supervisor's merge, and are not counted), their
// tasks and those tasks' messages, memories, presets, Pano docs, and the
// account settings it sets.
type AccountImport struct {
	Workspaces int
	Tasks      int
	Messages   int
	Memories   int
	Presets    int
	PanoDocs   int
	Settings   int
}
