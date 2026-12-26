// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

// ShownTask is a task a file of which a Pano doc shows by its address. It is
// no table.
type ShownTask struct {
	DocID, TaskID, UserID int64
}
