// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

type (
	// DocVersion tells whether what a Pano doc shows can have changed: its
	// text's version, and how many comments it has.
	DocVersion struct {
		ID, Version, Comments int64
	}

	// ShownFile is a task's file that a Pano doc, or a comment on it, shows by
	// its address.
	ShownFile struct {
		DocID, TaskID int64
		ID            string
	}
)
