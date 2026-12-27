// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// ── Workflow HTTP mappers ─────────────────────────────────────────────────────

func FromHTTPRequestToCreateWorkflowRequestEntity(c fiber.Ctx) *entity.CreateWorkflowRequest {
	var payload view.CreateWorkflowRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	if payload.Name == "" {
		return nil
	}
	return &entity.CreateWorkflowRequest{
		Name:         payload.Name,
		Description:  payload.Description,
		StartEventID: monoflake.IDFromBase62(payload.StartEventID).Int64(),
	}
}

func FromCreateWorkflowResponseEntityToHTTPResponse(rs *entity.CreateWorkflowResponse) []byte {
	payload, _ := json.Marshal(view.CreateWorkflowResponse{Workflow: fromEntityWorkflowToView(rs.Workflow)})
	return payload
}

func FromHTTPRequestToGetWorkflowRequestEntity(c fiber.Ctx) *entity.GetWorkflowRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.GetWorkflowRequest{ID: id}
}

func FromGetWorkflowResponseEntityToHTTPResponse(rs *entity.GetWorkflowResponse) []byte {
	payload, _ := json.Marshal(view.GetWorkflowResponse{Workflow: fromEntityWorkflowToView(rs.Workflow)})
	return payload
}

func FromListWorkflowsResponseEntityToHTTPResponse(rs *entity.ListWorkflowsResponse) []byte {
	workflows := make([]view.WorkflowListItem, len(rs.Workflows))
	for i, w := range rs.Workflows {
		shape := rs.Shapes[w.ID]
		workflows[i] = view.WorkflowListItem{Workflow: fromEntityWorkflowToView(w), StepCount: shape.Steps, WorkspaceCount: shape.Workspaces}
	}
	payload, _ := json.Marshal(view.ListWorkflowsResponse{Workflows: workflows})
	return payload
}

// FromHTTPRequestToUpdateWorkflowRequestEntity carries each field through as a
// pointer so the controller can tell "omitted" from "cleared": the graph editor
// PATCHes only `layout` on every node drag, and that must not wipe the name.
func FromHTTPRequestToUpdateWorkflowRequestEntity(c fiber.Ctx) *entity.UpdateWorkflowRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	var payload view.UpdateWorkflowRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	rq := &entity.UpdateWorkflowRequest{
		ID:          id,
		Name:        payload.Name,
		Description: payload.Description,
	}
	if payload.StartEventID != nil {
		startEventID := monoflake.IDFromBase62(*payload.StartEventID).Int64()
		rq.StartEventID = &startEventID
	}
	if payload.Layout != nil {
		layout := string(*payload.Layout)
		rq.Layout = &layout
	}
	return rq
}

func FromUpdateWorkflowResponseEntityToHTTPResponse(rs *entity.UpdateWorkflowResponse) []byte {
	payload, _ := json.Marshal(view.UpdateWorkflowResponse{Workflow: fromEntityWorkflowToView(rs.Workflow)})
	return payload
}

func FromHTTPRequestToDeleteWorkflowRequestEntity(c fiber.Ctx) *entity.DeleteWorkflowRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.DeleteWorkflowRequest{ID: id}
}

// ── WorkflowStep HTTP mappers ─────────────────────────────────────────────────

func FromHTTPRequestToCreateWorkflowStepRequestEntity(c fiber.Ctx) *entity.CreateWorkflowStepRequest {
	workflowID := monoflake.IDFromBase62(c.Params("id")).Int64()
	if workflowID == 0 {
		return nil
	}
	var payload view.CreateWorkflowStepRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	eventID := monoflake.IDFromBase62(payload.EventID).Int64()
	workspaceID := monoflake.IDFromBase62(payload.WorkspaceID).Int64()
	if payload.Title == "" || eventID == 0 || workspaceID == 0 {
		return nil
	}
	assignee := payload.Assignee
	if assignee == "" {
		assignee = "agent"
	}
	return &entity.CreateWorkflowStepRequest{
		WorkflowID:       workflowID,
		EventID:          eventID,
		WorkspaceID:      workspaceID,
		EmitEventID:      monoflake.IDFromBase62(payload.EmitEventID).Int64(),
		Title:            payload.Title,
		Body:             payload.Body,
		Assignee:         assignee,
		AllowAllCommands: payload.AllowAllCommands,
	}
}

func FromCreateWorkflowStepResponseEntityToHTTPResponse(rs *entity.CreateWorkflowStepResponse) []byte {
	payload, _ := json.Marshal(view.CreateWorkflowStepResponse{WorkflowStep: fromEntityWorkflowStepToView(rs.WorkflowStep)})
	return payload
}

func FromHTTPRequestToListWorkflowStepsRequestEntity(c fiber.Ctx) *entity.ListWorkflowStepsRequest {
	workflowID := monoflake.IDFromBase62(c.Params("id")).Int64()
	if workflowID == 0 {
		return nil
	}
	return &entity.ListWorkflowStepsRequest{WorkflowID: workflowID}
}

func FromListWorkflowStepsResponseEntityToHTTPResponse(rs *entity.ListWorkflowStepsResponse) []byte {
	payload, _ := json.Marshal(view.ListWorkflowStepsResponse{WorkflowSteps: workflowStepViews(rs.WorkflowSteps), UpdatesKeepOmitted: true})
	return payload
}

// FromListWorkflowStepsResponseEntityToMCPResponse says nothing of changing a
// step in place: the account server has no action that does.
func FromListWorkflowStepsResponseEntityToMCPResponse(rs *entity.ListWorkflowStepsResponse) []byte {
	payload, _ := json.Marshal(view.ListWorkflowStepsResponse{WorkflowSteps: workflowStepViews(rs.WorkflowSteps)})
	return payload
}

func workflowStepViews(es []entity.WorkflowStep) []view.WorkflowStep {
	steps := make([]view.WorkflowStep, len(es))
	for i, s := range es {
		steps[i] = fromEntityWorkflowStepToView(s)
	}
	return steps
}

func FromHTTPRequestToUpdateWorkflowStepRequestEntity(c fiber.Ctx) *entity.UpdateWorkflowStepRequest {
	workflowID := monoflake.IDFromBase62(c.Params("id")).Int64()
	id := monoflake.IDFromBase62(c.Params("stepID")).Int64()
	if workflowID == 0 || id == 0 {
		return nil
	}
	var payload view.UpdateWorkflowStepRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	rq := &entity.UpdateWorkflowStepRequest{
		ID:               id,
		WorkflowID:       workflowID,
		Title:            payload.Title,
		Body:             payload.Body,
		Assignee:         payload.Assignee,
		AllowAllCommands: payload.AllowAllCommands,
	}
	if payload.Title != nil && *payload.Title == "" || payload.Assignee != nil && *payload.Assignee == "" {
		return nil
	}
	// An id that does not read as one is refused, not taken for none: only an
	// empty emit event means none.
	if v := payload.WorkspaceID; v != nil {
		workspaceID := monoflake.IDFromBase62(*v).Int64()
		if workspaceID == 0 {
			return nil
		}
		rq.WorkspaceID = &workspaceID
	}
	if v := payload.EmitEventID; v != nil {
		emitEventID := monoflake.IDFromBase62(*v).Int64()
		if *v != "" && emitEventID == 0 {
			return nil
		}
		rq.EmitEventID = &emitEventID
	}
	return rq
}

func FromUpdateWorkflowStepResponseEntityToHTTPResponse(rs *entity.UpdateWorkflowStepResponse) []byte {
	payload, _ := json.Marshal(view.UpdateWorkflowStepResponse{WorkflowStep: fromEntityWorkflowStepToView(rs.WorkflowStep)})
	return payload
}

func FromHTTPRequestToDeleteWorkflowStepRequestEntity(c fiber.Ctx) *entity.DeleteWorkflowStepRequest {
	workflowID := monoflake.IDFromBase62(c.Params("id")).Int64()
	id := monoflake.IDFromBase62(c.Params("stepID")).Int64()
	if workflowID == 0 || id == 0 {
		return nil
	}
	return &entity.DeleteWorkflowStepRequest{ID: id, WorkflowID: workflowID}
}

func FromHTTPRequestToListTasksFromWorkflowRequestEntity(c fiber.Ctx) *entity.ListTasksFromWorkflowRequest {
	workflowID := monoflake.IDFromBase62(c.Params("id")).Int64()
	if workflowID == 0 {
		return nil
	}
	return &entity.ListTasksFromWorkflowRequest{WorkflowID: workflowID}
}

func FromListTasksFromWorkflowResponseEntityToHTTPResponse(rs *entity.ListTasksFromWorkflowResponse) []byte {
	tasks := make([]view.Task, len(rs.Tasks))
	for i, t := range rs.Tasks {
		tasks[i] = FromEntityTaskToView(t)
	}
	payload, _ := json.Marshal(view.ListTasksResponse{Tasks: tasks})
	return payload
}

// ── Workflow text HTTP mappers ────────────────────────────────────────────────

func FromHTTPRequestToGetWorkflowTextRequestEntity(c fiber.Ctx) *entity.GetWorkflowTextRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.GetWorkflowTextRequest{ID: id}
}

func FromGetWorkflowTextResponseEntityToHTTPResponse(rs *entity.GetWorkflowTextResponse) []byte {
	payload, _ := json.Marshal(view.GetWorkflowTextResponse{Text: rs.Text, Version: rs.Version})
	return payload
}

func FromHTTPRequestToReplaceWorkflowFromTextRequestEntity(c fiber.Ctx) *entity.ReplaceWorkflowFromTextRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	var payload view.ReplaceWorkflowFromTextRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	return &entity.ReplaceWorkflowFromTextRequest{ID: id, Text: payload.Text, Version: payload.Version}
}

func FromReplaceWorkflowFromTextResponseEntityToHTTPResponse(rs *entity.ReplaceWorkflowFromTextResponse) []byte {
	payload, _ := json.Marshal(view.ReplaceWorkflowFromTextResponse{
		Workflow:  fromEntityWorkflowToView(rs.Workflow),
		StepCount: rs.StepCount,
	})
	return payload
}

// FromWorkflowChangedToHTTPResponse refuses a text save over a changed
// workflow, with what it now reads.
func FromWorkflowChangedToHTTPResponse(message, text, version string) []byte {
	payload, _ := json.Marshal(view.WorkflowTextConflictResponse{
		Error: view.WorkflowTextError{Message: message}, Text: text, Version: version,
	})
	return payload
}

// FromWorkflowTextErrorToHTTPResponse renders a parse failure with its line
// number preserved, so the editor can point at the row instead of making the
// user re-read the whole document.
func FromWorkflowTextErrorToHTTPResponse(message string, line int) []byte {
	payload, _ := json.Marshal(view.WorkflowTextErrorResponse{
		Error: view.WorkflowTextError{Message: message, Line: line},
	})
	return payload
}

// ── Internal entity↔view mappers ──────────────────────────────────────────────

func fromEntityWorkflowToView(w entity.Workflow) view.Workflow {
	v := view.Workflow{
		ID:          monoflake.ID(w.ID).String(),
		CreatedAt:   w.CreatedAt,
		UpdatedAt:   w.UpdatedAt,
		Name:        w.Name,
		Description: w.Description,
	}
	if w.StartEventID != 0 {
		v.StartEventID = monoflake.ID(w.StartEventID).String()
	}
	// Emit the stored layout only when it is valid JSON: it lands in a
	// json.RawMessage, so a malformed value would corrupt the whole response
	// body rather than just this field.
	if json.Valid([]byte(w.Layout)) {
		v.Layout = json.RawMessage(w.Layout)
	}
	return v
}

func fromEntityWorkflowStepToView(s entity.WorkflowStep) view.WorkflowStep {
	v := view.WorkflowStep{
		ID:               monoflake.ID(s.ID).String(),
		CreatedAt:        s.CreatedAt,
		WorkflowID:       monoflake.ID(s.WorkflowID).String(),
		EventID:          monoflake.ID(s.EventID).String(),
		WorkspaceID:      monoflake.ID(s.WorkspaceID).String(),
		Title:            s.Title,
		Body:             s.Body,
		Assignee:         s.Assignee,
		AllowAllCommands: s.AllowAllCommands,
	}
	if s.EmitEventID != 0 {
		v.EmitEventID = monoflake.ID(s.EmitEventID).String()
	}
	return v
}
