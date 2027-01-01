// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

type (
	// Automation is an event trigger, a workflow step or a schedule.
	Automation struct {
		ID           string            `json:"id"`
		Kind         string            `json:"kind"`
		Title        string            `json:"title"`
		WorkspaceID  string            `json:"workspaceId,omitempty"`
		EventID      string            `json:"eventId,omitempty"`
		EventName    string            `json:"eventName,omitempty"`
		WorkflowID   string            `json:"workflowId,omitempty"`
		WorkflowName string            `json:"workflowName,omitempty"`
		CronSchedule string            `json:"cronSchedule,omitempty"`
		PausedAt     *time.Time        `json:"pausedAt,omitempty"`
		MadeBy       *PausedTaskPerson `json:"madeBy,omitempty"`
		ChangedBy    *PausedTaskPerson `json:"changedBy,omitempty"`
	}

	ListPausedWorkResponse struct {
		Paused        []Automation   `json:"paused"`
		Total         int64          `json:"total"`
		AgentMade     []Automation   `json:"agentMade"`
		Hooks         []HookAddress  `json:"hooks"`
		SlackChannels []SlackChannel `json:"slackChannels"`
		LeftUserIDs   []string       `json:"leftUserIds"`
	}

	// HookAddress is a hook registration, without its address.
	HookAddress struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
	}

	SlackChannel struct {
		WorkspaceID string `json:"workspaceId"`
		Name        string `json:"name"`
	}

	StartPausedWorkRequest struct {
		TriggerIDs []string `json:"triggerIds"`
		StepIDs    []string `json:"stepIds"`
		All        bool     `json:"all"`
	}

	StartPausedWorkResponse struct {
		Started []string `json:"started"`
	}
)
