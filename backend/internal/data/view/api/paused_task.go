// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// PausedTaskPerson is who made or changed a task. Name and email are empty for
	// somebody whose account was deleted.
	PausedTaskPerson struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	PausedTask struct {
		ID           string           `json:"id"`
		WorkspaceID  string           `json:"workspaceId"`
		Title        string           `json:"title"`
		CronSchedule string           `json:"cronSchedule,omitempty"`
		CreatedAt    time.Time        `json:"createdAt"`
		PausedAt     time.Time        `json:"pausedAt"`
		MadeBy       PausedTaskPerson `json:"madeBy"`
		ChangedBy    PausedTaskPerson `json:"changedBy"`
	}

	ListPausedTasksResponse struct {
		Tasks []PausedTask `json:"tasks"`
		// Total counts them all, those past the list's limit too.
		Total int64 `json:"total"`
	}

	StartPausedTasksRequest struct {
		TaskIDs []string `json:"taskIds"`
		All     bool     `json:"all"`
	}

	StartPausedTasksResponse struct {
		Started []string `json:"started"`
	}
)
