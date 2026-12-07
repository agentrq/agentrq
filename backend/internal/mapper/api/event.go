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

// ── Event HTTP mappers ────────────────────────────────────────────────────────

func FromHTTPRequestToCreateEventRequestEntity(c fiber.Ctx) *entity.CreateEventRequest {
	var payload view.CreateEventRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	if payload.Name == "" {
		return nil
	}
	return &entity.CreateEventRequest{
		Name:              payload.Name,
		PayloadGuidelines: payload.PayloadGuidelines,
	}
}

func FromCreateEventResponseEntityToHTTPResponse(rs *entity.CreateEventResponse) []byte {
	payload, _ := json.Marshal(view.CreateEventResponse{Event: fromEntityEventToView(rs.Event)})
	return payload
}

func FromHTTPRequestToGetEventRequestEntity(c fiber.Ctx) *entity.GetEventRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.GetEventRequest{ID: id}
}

func FromGetEventResponseEntityToHTTPResponse(rs *entity.GetEventResponse) []byte {
	payload, _ := json.Marshal(view.GetEventResponse{Event: fromEntityEventToView(rs.Event)})
	return payload
}

func FromListEventsResponseEntityToHTTPResponse(rs *entity.ListEventsResponse) []byte {
	events := make([]view.Event, len(rs.Events))
	for i, e := range rs.Events {
		events[i] = fromEntityEventToView(e)
	}
	payload, _ := json.Marshal(view.ListEventsResponse{Events: events})
	return payload
}

func FromHTTPRequestToUpdateEventRequestEntity(c fiber.Ctx) *entity.UpdateEventRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	var payload view.UpdateEventRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	return &entity.UpdateEventRequest{ID: id, PayloadGuidelines: payload.PayloadGuidelines}
}

func FromUpdateEventResponseEntityToHTTPResponse(rs *entity.UpdateEventResponse) []byte {
	payload, _ := json.Marshal(view.UpdateEventResponse{Event: fromEntityEventToView(rs.Event)})
	return payload
}

func FromHTTPRequestToDeleteEventRequestEntity(c fiber.Ctx) *entity.DeleteEventRequest {
	id := monoflake.IDFromBase62(c.Params("id")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.DeleteEventRequest{ID: id}
}

// ── EventTrigger HTTP mappers ─────────────────────────────────────────────────

func FromHTTPRequestToCreateEventTriggerRequestEntity(c fiber.Ctx) *entity.CreateEventTriggerRequest {
	eventID := monoflake.IDFromBase62(c.Params("id")).Int64()
	if eventID == 0 {
		return nil
	}
	var payload view.CreateEventTriggerRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID, projectID, ok := triggerTarget(payload.WorkspaceID, payload.ProjectID)
	if payload.Title == "" || !ok {
		return nil
	}
	assignee := payload.Assignee
	if assignee == "" {
		assignee = "agent"
	}
	return &entity.CreateEventTriggerRequest{
		EventID:          eventID,
		WorkspaceID:      workspaceID,
		Title:            payload.Title,
		Body:             payload.Body,
		Assignee:         assignee,
		CronSchedule:     payload.CronSchedule,
		AllowAllCommands: payload.AllowAllCommands,
		EmitEventID:      monoflake.IDFromBase62(payload.EmitEventID).Int64(),
		ProjectID:        projectID,
	}
}

func FromCreateEventTriggerResponseEntityToHTTPResponse(rs *entity.CreateEventTriggerResponse) []byte {
	payload, _ := json.Marshal(view.CreateEventTriggerResponse{EventTrigger: fromEntityEventTriggerToView(rs.EventTrigger)})
	return payload
}

func FromHTTPRequestToUpdateEventTriggerRequestEntity(c fiber.Ctx) *entity.UpdateEventTriggerRequest {
	id := monoflake.IDFromBase62(c.Params("triggerID")).Int64()
	if id == 0 {
		return nil
	}
	var payload view.UpdateEventTriggerRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID, projectID, ok := triggerTarget(payload.WorkspaceID, payload.ProjectID)
	if payload.Title == "" || !ok {
		return nil
	}
	assignee := payload.Assignee
	if assignee == "" {
		assignee = "agent"
	}
	return &entity.UpdateEventTriggerRequest{
		ID:               id,
		WorkspaceID:      workspaceID,
		Title:            payload.Title,
		Body:             payload.Body,
		Assignee:         assignee,
		CronSchedule:     payload.CronSchedule,
		AllowAllCommands: payload.AllowAllCommands,
		EmitEventID:      monoflake.IDFromBase62(payload.EmitEventID).Int64(),
		ProjectID:        projectID,
	}
}

func FromUpdateEventTriggerResponseEntityToHTTPResponse(rs *entity.UpdateEventTriggerResponse) []byte {
	payload, _ := json.Marshal(view.UpdateEventTriggerResponse{EventTrigger: fromEntityEventTriggerToView(rs.EventTrigger)})
	return payload
}

// FromGetEventTriggerResponseEntityToHTTPResponse renders a single trigger.
// The REST API has no route for one — the UI reads them a whole event at a
// time — but an agent working from a trigger ID has nothing to list.
func FromGetEventTriggerResponseEntityToHTTPResponse(rs *entity.GetEventTriggerResponse) []byte {
	payload, _ := json.Marshal(view.GetEventTriggerResponse{EventTrigger: fromEntityEventTriggerToView(rs.EventTrigger)})
	return payload
}

func FromListEventTriggersResponseEntityToHTTPResponse(rs *entity.ListEventTriggersResponse) []byte {
	triggers := make([]view.EventTrigger, len(rs.EventTriggers))
	for i, t := range rs.EventTriggers {
		triggers[i] = fromEntityEventTriggerToView(t)
	}
	payload, _ := json.Marshal(view.ListEventTriggersResponse{EventTriggers: triggers})
	return payload
}

func FromHTTPRequestToDeleteEventTriggerRequestEntity(c fiber.Ctx) *entity.DeleteEventTriggerRequest {
	id := monoflake.IDFromBase62(c.Params("triggerID")).Int64()
	if id == 0 {
		return nil
	}
	return &entity.DeleteEventTriggerRequest{ID: id}
}

func FromListTasksFromEventResponseEntityToHTTPResponse(rs *entity.ListTasksFromEventResponse) []byte {
	tasks := make([]view.Task, len(rs.Tasks))
	for i, t := range rs.Tasks {
		tasks[i] = FromEntityTaskToView(t)
	}
	issues := make([]view.Issue, len(rs.Issues))
	for i, iss := range rs.Issues {
		issues[i] = FromIssueEntityToView(iss)
		issues[i].Description = ""
	}
	payload, _ := json.Marshal(view.EventTasksResponse{Tasks: tasks, Issues: issues})
	return payload
}

// ── Internal entity↔view mappers ──────────────────────────────────────────────

func fromEntityEventToView(e entity.Event) view.Event {
	return view.Event{
		ID:                monoflake.ID(e.ID).String(),
		CreatedAt:         e.CreatedAt,
		UpdatedAt:         e.UpdatedAt,
		Name:              e.Name,
		PayloadGuidelines: e.PayloadGuidelines,
	}
}

// triggerTarget reads a trigger's workspace and project ids: exactly one of
// them, a valid id, or not ok.
func triggerTarget(workspace, project string) (int64, int64, bool) {
	w, p := monoflake.IDFromBase62(workspace).Int64(), monoflake.IDFromBase62(project).Int64()
	if w < 0 || p < 0 || (w == 0) == (p == 0) {
		return 0, 0, false
	}
	return w, p, true
}

func fromEntityEventTriggerToView(t entity.EventTrigger) view.EventTrigger {
	v := view.EventTrigger{
		ID:               monoflake.ID(t.ID).String(),
		CreatedAt:        t.CreatedAt,
		EventID:          monoflake.ID(t.EventID).String(),
		Title:            t.Title,
		Body:             t.Body,
		Assignee:         t.Assignee,
		CronSchedule:     t.CronSchedule,
		AllowAllCommands: t.AllowAllCommands,
	}
	if t.EmitEventID != 0 {
		v.EmitEventID = monoflake.ID(t.EmitEventID).String()
	}
	if t.WorkspaceID != 0 {
		v.WorkspaceID = monoflake.ID(t.WorkspaceID).String()
	}
	if t.ProjectID != 0 {
		v.ProjectID = monoflake.ID(t.ProjectID).String()
	}
	return v
}
