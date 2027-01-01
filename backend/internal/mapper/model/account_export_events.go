// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// pausedWork is the status of a trigger or step that waits since somebody
// left.
const pausedWork = "paused"

// FromEventModelToAccountExport is an event as an export has it.
func FromEventModelToAccountExport(e model.Event) entity.AccountExportEvent {
	return entity.AccountExportEvent{ID: e.ID, Name: e.Name, PayloadGuidelines: e.PayloadGuidelines}
}

// FromEventTriggerModelToAccountExport is a trigger as an export has it.
func FromEventTriggerModelToAccountExport(t model.EventTrigger) entity.AccountExportTrigger {
	return entity.AccountExportTrigger{
		ID: t.ID, TargetKind: t.TargetKind, TargetID: t.TargetID,
		AccountExportWork: entity.AccountExportWork{
			EventID: t.EventID, EmitEventID: t.EmitEventID, WorkspaceID: t.WorkspaceID, Title: t.Title, Body: t.Body,
			Assignee: t.Assignee, CreatedBy: t.CreatedBy, AllowAllCommands: t.AllowAllCommands, Paused: t.Status == pausedWork,
		},
	}
}

// FromWorkflowModelToAccountExport is a workflow as an export has it. A
// layout that is not JSON would spoil the whole file: the page then places
// the boxes itself.
func FromWorkflowModelToAccountExport(w model.Workflow) entity.AccountExportWorkflow {
	out := entity.AccountExportWorkflow{ID: w.ID, Name: w.Name, Description: w.Description, StartEventID: w.StartEventID}
	if json.Valid(w.Layout) {
		out.Layout = json.RawMessage(w.Layout)
	}
	return out
}

// FromWorkflowStepModelToAccountExport is a workflow's step as an export has
// it.
func FromWorkflowStepModelToAccountExport(s model.WorkflowStep) entity.AccountExportWorkflowStep {
	return entity.AccountExportWorkflowStep{
		ID: s.ID, WorkflowID: s.WorkflowID,
		AccountExportWork: entity.AccountExportWork{
			EventID: s.EventID, EmitEventID: s.EmitEventID, WorkspaceID: s.WorkspaceID, Title: s.Title, Body: s.Body,
			Assignee: s.Assignee, CreatedBy: s.CreatedBy, AllowAllCommands: s.AllowAllCommands, Paused: s.Status == pausedWork,
		},
	}
}

// FromWorkspaceEntityToAccountExport is a workspace as an export has it: of the
// tools and commands its agent may use unasked, only that there are any.
func FromWorkspaceEntityToAccountExport(w entity.Workspace) entity.AccountExportWorkspace {
	out := entity.AccountExportWorkspace{
		ID: w.ID, Name: w.Name, Description: w.Description, Icon: w.Icon,
		WorkingDirectory: w.WorkingDirectory, SelfLearningLoopNote: w.SelfLearningLoopNote,
		ForkOfID: w.ForkOfID, CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt,
		ClearContextDefault: &w.ClearContextDefault, InputSendDelaySeconds: &w.InputSendDelaySeconds,
		AllowAllCommands: w.AllowAllCommands, AllowedTools: len(w.AutoAllowedTools) > 0,
	}
	if n := w.NotificationSettings; n != nil {
		out.Notifications = &entity.AccountExportNotifications{
			TaskCreated: n.TaskCreated, TaskStatusUpdated: n.TaskStatusUpdated, TaskReceivedMessage: n.TaskReceivedMessage,
			WorkspaceArchived: n.WorkspaceArchived, WorkspaceUnarchived: n.WorkspaceUnarchived, AgentNeedsInput: n.AgentNeedsInput,
		}
		for _, channel := range n.Channels {
			out.Notifications.Email = out.Notifications.Email || channel == entity.NotificationEmail
		}
	}
	return out
}

func statusOf(w entity.AccountExportWork) string {
	if w.Paused {
		return pausedWork
	}
	return ""
}

// fromImportedTriggerToModel is a trigger coming in: whoever brings it in is
// who its work is for, and it runs no command unasked.
func fromImportedTriggerToModel(p entity.AccountImportPlan, t entity.AccountExportTrigger) model.EventTrigger {
	return model.EventTrigger{
		ID: t.ID, CreatedAt: p.Now, UpdatedAt: p.Now, UserID: p.UserID, EventID: t.EventID, EmitEventID: t.EmitEventID, WorkspaceID: t.WorkspaceID,
		TargetKind: t.TargetKind, TargetID: t.TargetID,
		Title: t.Title, Body: t.Body, Assignee: t.Assignee, CreatedBy: t.CreatedBy, Status: statusOf(t.AccountExportWork),
		MadeForUserID: p.PersonID, ChangedForUserID: p.PersonID,
	}
}

// fromImportedStepToModel is a step coming in, as a trigger does.
func fromImportedStepToModel(p entity.AccountImportPlan, s entity.AccountExportWorkflowStep) model.WorkflowStep {
	return model.WorkflowStep{
		ID: s.ID, WorkflowID: s.WorkflowID, CreatedAt: p.Now, UpdatedAt: p.Now, UserID: p.UserID, EventID: s.EventID, EmitEventID: s.EmitEventID, WorkspaceID: s.WorkspaceID,
		Title: s.Title, Body: s.Body, Assignee: s.Assignee, CreatedBy: s.CreatedBy, Status: statusOf(s.AccountExportWork),
		MadeForUserID: p.PersonID, ChangedForUserID: p.PersonID,
	}
}
