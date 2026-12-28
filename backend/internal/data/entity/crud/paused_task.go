// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

type (
	// PausedTaskPerson is who made or changed a task; the name and address of one
	// whose account is gone are empty.
	PausedTaskPerson struct {
		ID          int64
		Name, Email string
	}

	// PausedTask is a task that waits since somebody left the account.
	PausedTask struct {
		Task              Task
		MadeBy, ChangedBy PausedTaskPerson
		PausedAt          time.Time
	}

	// ListPausedTasksRequest names the account, base62.
	ListPausedTasksRequest struct{ UserID string }

	// ListPausedTasksResponse holds the longest paused of Total.
	ListPausedTasksResponse struct {
		Tasks []PausedTask
		Total int64
	}

	// StartPausedTasksRequest starts tasks of the account UserID as
	// PersonID's: those of TaskIDs, or All.
	StartPausedTasksRequest struct {
		UserID, PersonID string
		TaskIDs          []int64
		All              bool
	}

	StartPausedTasksResponse struct{ Tasks []Task }
)
