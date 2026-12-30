// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// The kinds of an Automation.
const (
	AutomationTrigger  = "trigger"
	AutomationStep     = "step"
	AutomationSchedule = "schedule"
)

type (
	// Automation is what starts tasks by itself: an event trigger, a workflow
	// step, or a schedule.
	Automation struct {
		ID                      int64
		Kind, Title             string
		WorkspaceID             int64
		EventID, WorkflowID     int64
		EventName, WorkflowName string
		CronSchedule            string
		PausedAt                time.Time
		MadeBy, ChangedBy       PausedTaskPerson
	}

	// ListPausedWorkRequest names the account, base62. Shared says several
	// people work in it, so what an agent made for nobody known is listed too.
	ListPausedWorkRequest struct {
		UserID string
		Shared bool
	}

	// ListPausedWorkResponse holds the paused triggers and steps, and what an
	// agent made that nobody is known for, which runs. Once somebody has left
	// the account it holds what they may know or reach too, which goes on as it
	// is: the hook addresses and the Slack channels. LeftUserIDs says who left,
	// so that an add-on's part of the page can list what else they are part of.
	ListPausedWorkResponse struct {
		Paused        []Automation
		Total         int64 // of the paused ones, past those listed
		AgentMade     []Automation
		Hooks         []HookAddress
		SlackChannels []SlackChannel
		LeftUserIDs   []int64
	}

	HookAddress struct {
		ID      int64
		Name    string
		Enabled bool
	}

	SlackChannel struct {
		WorkspaceID int64
		Name        string
	}

	// StartPausedWorkRequest starts triggers and steps of the account UserID as
	// PersonID's: those named, or All.
	StartPausedWorkRequest struct {
		UserID, PersonID    string
		TriggerIDs, StepIDs []int64
		All                 bool
	}

	StartPausedWorkResponse struct{ TriggerIDs, StepIDs []int64 }
)
