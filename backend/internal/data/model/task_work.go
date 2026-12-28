// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// MadeFor is whose work t was made as: its creator's when a server from before
// that column wrote it.
func (t Task) MadeFor() int64 {
	if t.MadeForUserID != 0 {
		return t.MadeForUserID
	}
	return t.CreatedByUserID
}
