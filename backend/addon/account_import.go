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
	// Unchanged counts the records left as they are: older than the file
	// the account imported last, or already the account's.
	Unchanged int
	// Skipped says, for a person, of each record left out that they should
	// know of: one whose place in the account cannot be told for sure, or
	// whose id another account holds.
	Skipped []string
}
