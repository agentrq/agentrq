// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	apiMapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Events and their triggers, over MCP.
//
// A supervisor could already create workspaces and put tasks in them, but not
// the thing that turns those into a system: an event is a named signal one
// workspace publishes, and a trigger is a standing instruction to create a
// task somewhere else when it fires. Without these tools every hand-off had to
// be arranged by the supervisor itself, task by task.
//
// Each handler is a thin wrapper over the same controller method the REST API
// calls, so an agent gets no path the UI does not have and no validation the
// UI does not enforce: the event-name format, cron granularity, ownership of
// the target workspace, and the existence of a chained event are all checked
// in the controller.

// ── Params ────────────────────────────────────────────────────────────────────

type CreateEventParams struct {
	Name              string `json:"name" jsonschema:"Event name, lowercase and unique for this account: ^[a-z][a-z0-9_]{0,128}$"`
	PayloadGuidelines string `json:"payloadGuidelines,omitempty" jsonschema:"What a publisher should put in the payload. Shown to the agent that publishes this event"`
}

type GetEventParams struct {
	EventID string `json:"eventId" jsonschema:"Event ID (base62)"`
}

type UpdateEventParams struct {
	EventID           string `json:"eventId" jsonschema:"Event ID (base62)"`
	PayloadGuidelines string `json:"payloadGuidelines" jsonschema:"Replaces the current guidelines. The event's name cannot be changed"`
}

type DeleteEventParams struct {
	EventID string `json:"eventId" jsonschema:"Event ID (base62)"`
}

// CreateEventTriggerParams is a trigger into a workspace. A server whose
// add-ons have a trigger target takes CreateTargetEventTriggerParams instead,
// the same fields with targetKind and targetId, so a server without one
// never offers them.
type CreateEventTriggerParams struct {
	EventID          string `json:"eventId" jsonschema:"The event this trigger listens to"`
	WorkspaceID      string `json:"workspaceId" jsonschema:"The workspace the task is created in"`
	Title            string `json:"title" jsonschema:"Task title, at most 255 characters. {{EVENT_SUBJECT}} is replaced with the event's one-line subject, such as Jira issue ABC-1234, which a hook sets; nothing else is substituted here"`
	Body             string `json:"body,omitempty" jsonschema:"Task body. {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} are replaced with what the publisher sent"`
	Assignee         string `json:"assignee,omitempty" jsonschema:"enum: agent, human. Defaults to agent"`
	CronSchedule     string `json:"cronSchedule,omitempty" jsonschema:"Optional cron schedule for the spawned task. Hourly granularity at most: the minute field must be a single fixed number"`
	AllowAllCommands bool   `json:"allowAllCommands,omitempty" jsonschema:"Let the spawned task run commands without asking for permission"`
	EmitEventID      string `json:"emitEventId,omitempty" jsonschema:"Event to publish when the spawned task completes. This is how one system hands off to the next"`
	// TargetKind and TargetID are never read from a payload here: a server
	// whose add-ons have a trigger target takes the Target variant instead.
	TargetKind string `json:"-"`
	TargetID   string `json:"-"`
}

// CreateTargetEventTriggerParams is CreateEventTriggerParams with
// targetKind and targetId. Its fields match one for one, so one converts to
// the other.
type CreateTargetEventTriggerParams struct {
	EventID          string `json:"eventId" jsonschema:"The event this trigger listens to"`
	WorkspaceID      string `json:"workspaceId,omitempty" jsonschema:"The workspace the task is created in. Name this, or targetKind and targetId, not both"`
	Title            string `json:"title" jsonschema:"Task title, at most 255 characters. {{EVENT_SUBJECT}} is replaced with the event's one-line subject, such as Jira issue ABC-1234, which a hook sets; nothing else is substituted here"`
	Body             string `json:"body,omitempty" jsonschema:"Task body. {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} are replaced with what the publisher sent"`
	Assignee         string `json:"assignee,omitempty" jsonschema:"enum: agent, human. Defaults to agent"`
	CronSchedule     string `json:"cronSchedule,omitempty" jsonschema:"Optional cron schedule for the spawned task. Hourly granularity at most: the minute field must be a single fixed number"`
	AllowAllCommands bool   `json:"allowAllCommands,omitempty" jsonschema:"Let the spawned task run commands without asking for permission"`
	EmitEventID      string `json:"emitEventId,omitempty" jsonschema:"Event to publish when the spawned task completes. This is how one system hands off to the next"`
	TargetKind       string `json:"targetKind,omitempty" jsonschema:"An add-on's target the trigger makes its work in, in place of a task in a workspace: help names the kinds. Name this and targetId, or workspaceId, not both; such a trigger takes no assignee, cronSchedule, allowAllCommands or emitEventId"`
	TargetID         string `json:"targetId,omitempty" jsonschema:"The id (base62) of the add-on's target targetKind names"`
}

type ListEventTriggersParams struct {
	EventID string `json:"eventId" jsonschema:"Event ID (base62)"`
}

type GetEventTriggerParams struct {
	TriggerID string `json:"triggerId" jsonschema:"Event trigger ID (base62)"`
}

// UpdateEventTriggerParams rewrites a trigger into a workspace; see
// CreateEventTriggerParams.
type UpdateEventTriggerParams struct {
	TriggerID        string `json:"triggerId" jsonschema:"Event trigger ID (base62)"`
	WorkspaceID      string `json:"workspaceId" jsonschema:"The workspace the task is created in"`
	Title            string `json:"title" jsonschema:"Task title, at most 255 characters. {{EVENT_SUBJECT}} is replaced with the event's one-line subject, such as Jira issue ABC-1234, which a hook sets; nothing else is substituted here"`
	Body             string `json:"body,omitempty" jsonschema:"Task body. {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} are replaced with what the publisher sent"`
	Assignee         string `json:"assignee,omitempty" jsonschema:"enum: agent, human. Defaults to agent"`
	CronSchedule     string `json:"cronSchedule,omitempty" jsonschema:"Optional cron schedule for the spawned task, hourly at most"`
	AllowAllCommands bool   `json:"allowAllCommands,omitempty" jsonschema:"Let the spawned task run commands without asking for permission"`
	EmitEventID      string `json:"emitEventId,omitempty" jsonschema:"Event to publish when the spawned task completes"`
	// TargetKind and TargetID are never read from a payload here: a server
	// whose add-ons have a trigger target takes the Target variant instead.
	TargetKind string `json:"-"`
	TargetID   string `json:"-"`
}

// UpdateTargetEventTriggerParams is UpdateEventTriggerParams with
// targetKind and targetId.
type UpdateTargetEventTriggerParams struct {
	TriggerID        string `json:"triggerId" jsonschema:"Event trigger ID (base62)"`
	WorkspaceID      string `json:"workspaceId,omitempty" jsonschema:"The workspace the task is created in. Name this, or targetKind and targetId, not both"`
	Title            string `json:"title" jsonschema:"Task title, at most 255 characters. {{EVENT_SUBJECT}} is replaced with the event's one-line subject, such as Jira issue ABC-1234, which a hook sets; nothing else is substituted here"`
	Body             string `json:"body,omitempty" jsonschema:"Task body. {{EVENT_PAYLOAD}} and {{EVENT_FAQ}} are replaced with what the publisher sent"`
	Assignee         string `json:"assignee,omitempty" jsonschema:"enum: agent, human. Defaults to agent"`
	CronSchedule     string `json:"cronSchedule,omitempty" jsonschema:"Optional cron schedule for the spawned task, hourly at most"`
	AllowAllCommands bool   `json:"allowAllCommands,omitempty" jsonschema:"Let the spawned task run commands without asking for permission"`
	EmitEventID      string `json:"emitEventId,omitempty" jsonschema:"Event to publish when the spawned task completes"`
	TargetKind       string `json:"targetKind,omitempty" jsonschema:"An add-on's target the trigger makes its work in, in place of a task in a workspace: help names the kinds. Name this and targetId, or workspaceId, not both; such a trigger takes no assignee, cronSchedule, allowAllCommands or emitEventId"`
	TargetID         string `json:"targetId,omitempty" jsonschema:"The id (base62) of the add-on's target targetKind names"`
}

type DeleteEventTriggerParams struct {
	TriggerID string `json:"triggerId" jsonschema:"Event trigger ID (base62)"`
}

type ListEventTasksParams struct {
	EventID string `json:"eventId" jsonschema:"Event ID (base62)"`
}

// ── Handlers ──────────────────────────────────────────────────────────────────

func (s *WorkspaceServer) handleListEvents(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listEvents", 0)
	res, err := s.crud.ListEvents(ctx, entity.ListEventsRequest{UserID: getUserID(ctx)})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromListEventsResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleCreateEvent(ctx context.Context, req *mcp.CallToolRequest, args CreateEventParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createEvent", 0)
	res, err := s.crud.CreateEvent(ctx, entity.CreateEventRequest{
		UserID:            getUserID(ctx),
		Name:              args.Name,
		PayloadGuidelines: args.PayloadGuidelines,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromCreateEventResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleGetEvent(ctx context.Context, req *mcp.CallToolRequest, args GetEventParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getEvent", 0)
	res, err := s.crud.GetEvent(ctx, entity.GetEventRequest{
		UserID: getUserID(ctx),
		ID:     parseID(args.EventID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromGetEventResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleUpdateEvent(ctx context.Context, req *mcp.CallToolRequest, args UpdateEventParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateEvent", 0)
	res, err := s.crud.UpdateEvent(ctx, entity.UpdateEventRequest{
		UserID:            getUserID(ctx),
		ID:                parseID(args.EventID),
		PayloadGuidelines: args.PayloadGuidelines,
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromUpdateEventResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleDeleteEvent(ctx context.Context, req *mcp.CallToolRequest, args DeleteEventParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "deleteEvent", 0)
	if err := s.crud.DeleteEvent(ctx, entity.DeleteEventRequest{
		UserID: getUserID(ctx),
		ID:     parseID(args.EventID),
	}); err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse("event deleted"), nil, nil
}

func (s *WorkspaceServer) handleCreateEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args CreateEventTriggerParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "createEventTrigger", parseID(args.WorkspaceID))
	res, err := s.crud.CreateEventTrigger(ctx, entity.CreateEventTriggerRequest{
		UserID:           getUserID(ctx),
		EventID:          parseID(args.EventID),
		WorkspaceID:      parseID(args.WorkspaceID),
		Title:            args.Title,
		Body:             args.Body,
		Assignee:         triggerAssignee(args.Assignee),
		CronSchedule:     args.CronSchedule,
		AllowAllCommands: args.AllowAllCommands,
		EmitEventID:      parseID(args.EmitEventID),
		TargetKind:       args.TargetKind,
		TargetID:         parseID(args.TargetID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromCreateEventTriggerResponseEntityToHTTPResponse(res))), nil, nil
}

// handleCreateTargetEventTrigger is handleCreateEventTrigger on a server
// that offers targetKind and targetId.
func (s *WorkspaceServer) handleCreateTargetEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args CreateTargetEventTriggerParams) (*mcp.CallToolResult, any, error) {
	return s.handleCreateEventTrigger(ctx, req, CreateEventTriggerParams(args))
}

func (s *WorkspaceServer) handleListEventTriggers(ctx context.Context, req *mcp.CallToolRequest, args ListEventTriggersParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listEventTriggers", 0)
	res, err := s.crud.ListEventTriggers(ctx, entity.ListEventTriggersRequest{
		UserID:  getUserID(ctx),
		EventID: parseID(args.EventID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromListEventTriggersResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleGetEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args GetEventTriggerParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "getEventTrigger", 0)
	res, err := s.crud.GetEventTrigger(ctx, entity.GetEventTriggerRequest{
		UserID: getUserID(ctx),
		ID:     parseID(args.TriggerID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromGetEventTriggerResponseEntityToHTTPResponse(res))), nil, nil
}

func (s *WorkspaceServer) handleUpdateEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args UpdateEventTriggerParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "updateEventTrigger", parseID(args.WorkspaceID))
	res, err := s.crud.UpdateEventTrigger(ctx, entity.UpdateEventTriggerRequest{
		UserID:           getUserID(ctx),
		ID:               parseID(args.TriggerID),
		WorkspaceID:      parseID(args.WorkspaceID),
		Title:            args.Title,
		Body:             args.Body,
		Assignee:         triggerAssignee(args.Assignee),
		CronSchedule:     args.CronSchedule,
		AllowAllCommands: args.AllowAllCommands,
		EmitEventID:      parseID(args.EmitEventID),
		TargetKind:       args.TargetKind,
		TargetID:         parseID(args.TargetID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromUpdateEventTriggerResponseEntityToHTTPResponse(res))), nil, nil
}

// handleUpdateTargetEventTrigger is handleUpdateEventTrigger on a server
// that offers targetKind and targetId.
func (s *WorkspaceServer) handleUpdateTargetEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args UpdateTargetEventTriggerParams) (*mcp.CallToolResult, any, error) {
	return s.handleUpdateEventTrigger(ctx, req, UpdateEventTriggerParams(args))
}

func (s *WorkspaceServer) handleDeleteEventTrigger(ctx context.Context, req *mcp.CallToolRequest, args DeleteEventTriggerParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "deleteEventTrigger", 0)
	if err := s.crud.DeleteEventTrigger(ctx, entity.DeleteEventTriggerRequest{
		UserID: getUserID(ctx),
		ID:     parseID(args.TriggerID),
	}); err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse("event trigger deleted"), nil, nil
}

func (s *WorkspaceServer) handleListEventTasks(ctx context.Context, req *mcp.CallToolRequest, args ListEventTasksParams) (*mcp.CallToolResult, any, error) {
	s.emitTelemetry(ctx, mcpevent.ActionMCPToolCall, "listEventTasks", 0)
	res, err := s.crud.ListTasksFromEvent(ctx, entity.ListTasksFromEventRequest{
		UserID:  getUserID(ctx),
		EventID: parseID(args.EventID),
	})
	if err != nil {
		return errorResponse(err), nil, nil
	}
	return textResponse(string(apiMapper.FromListTasksFromEventResponseEntityToHTTPResponse(res))), nil, nil
}

// triggerAssignee mirrors the REST mapper: a trigger with no assignee is for an
// agent, since a trigger exists to make something happen without being asked.
func triggerAssignee(assignee string) string {
	if assignee == "" {
		return "agent"
	}
	return assignee
}
