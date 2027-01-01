// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// exportEventsView puts the events of rs, and what follows from them, in out.
func exportEventsView(out *view.AccountExport, rs *entity.AccountExport) {
	out.Events = make([]view.AccountExportEvent, len(rs.Events))
	out.Triggers = make([]view.AccountExportTrigger, len(rs.Triggers))
	out.Workflows = make([]view.AccountExportWorkflow, len(rs.Workflows))
	out.WorkflowSteps = make([]view.AccountExportWorkflowStep, len(rs.WorkflowSteps))
	for i, e := range rs.Events {
		out.Events[i] = view.AccountExportEvent{ID: exportID(e.ID), Name: e.Name, PayloadGuidelines: e.PayloadGuidelines}
	}
	for i, t := range rs.Triggers {
		out.Triggers[i] = view.AccountExportTrigger{ID: exportID(t.ID), AccountExportWork: exportWorkView(t.AccountExportWork), TargetKind: t.TargetKind, TargetID: exportID(t.TargetID)}
	}
	for i, w := range rs.Workflows {
		out.Workflows[i] = view.AccountExportWorkflow{ID: exportID(w.ID), Name: w.Name, Description: w.Description, StartEventID: exportID(w.StartEventID), Layout: w.Layout}
	}
	for i, s := range rs.WorkflowSteps {
		out.WorkflowSteps[i] = view.AccountExportWorkflowStep{ID: exportID(s.ID), WorkflowID: exportID(s.WorkflowID), AccountExportWork: exportWorkView(s.AccountExportWork)}
	}
}

func exportWorkView(w entity.AccountExportWork) view.AccountExportWork {
	return view.AccountExportWork{
		EventID: exportID(w.EventID), EmitEventID: exportID(w.EmitEventID), WorkspaceID: exportID(w.WorkspaceID),
		Title: w.Title, Body: w.Body, Assignee: w.Assignee, CreatedBy: w.CreatedBy, AllowAllCommands: w.AllowAllCommands, Paused: w.Paused,
	}
}

func importWork(w view.AccountExportWork) entity.AccountExportWork {
	return entity.AccountExportWork{
		EventID: importID(w.EventID), EmitEventID: importID(w.EmitEventID), WorkspaceID: importID(w.WorkspaceID),
		Title: w.Title, Body: w.Body, Assignee: w.Assignee, CreatedBy: w.CreatedBy, AllowAllCommands: w.AllowAllCommands, Paused: w.Paused,
	}
}

// eventField reads the value of key into out, when it is one of the events'
// or what follows from them.
func (f *importFile) eventField(key string, out *entity.AccountExport) (known bool, err error) {
	switch key {
	case "events":
		out.HasEvents = true
		return true, f.array(func() error {
			var e view.AccountExportEvent
			err := f.value(&e)
			out.Events = append(out.Events, entity.AccountExportEvent{ID: importID(e.ID), Name: e.Name, PayloadGuidelines: e.PayloadGuidelines})
			return err
		})
	case "triggers":
		return true, f.array(func() error {
			var t view.AccountExportTrigger
			err := f.value(&t)
			out.Triggers = append(out.Triggers, entity.AccountExportTrigger{ID: importID(t.ID), AccountExportWork: importWork(t.AccountExportWork), TargetKind: t.TargetKind, TargetID: importID(t.TargetID)})
			return err
		})
	case "workflows":
		return true, f.array(func() error {
			var w view.AccountExportWorkflow
			err := f.value(&w)
			out.Workflows = append(out.Workflows, entity.AccountExportWorkflow{ID: importID(w.ID), Name: w.Name, Description: w.Description, StartEventID: importID(w.StartEventID), Layout: w.Layout})
			return err
		})
	case "workflowSteps":
		return true, f.array(func() error {
			var s view.AccountExportWorkflowStep
			err := f.value(&s)
			out.WorkflowSteps = append(out.WorkflowSteps, entity.AccountExportWorkflowStep{ID: importID(s.ID), WorkflowID: importID(s.WorkflowID), AccountExportWork: importWork(s.AccountExportWork)})
			return err
		})
	}
	return false, nil
}
