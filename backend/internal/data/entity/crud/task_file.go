// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// TaskFile is one file a task, or a message of it, names.
type TaskFile struct {
	TaskID int64
	// ParentID is the task's parent: for a scheduled run, its schedule,
	// whose files the run names.
	ParentID int64
	ID       string
	URL      string
}
