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

// FromHTTPRequestToWebhookRequestEntity reads a webhook's create or change,
// or nil when the body is not one.
func FromHTTPRequestToWebhookRequestEntity(c fiber.Ctx) *entity.WebhookRequest {
	var v view.WebhookRequest
	if err := json.Unmarshal(c.Body(), &v); err != nil {
		return nil
	}
	return &entity.WebhookRequest{URL: v.URL, Description: v.Description, Events: v.Events, Enabled: v.Enabled}
}

func fromWebhookEntityToView(e entity.Webhook) view.Webhook {
	events := e.Events
	if events == nil {
		events = []string{}
	}
	return view.Webhook{
		ID: monoflake.ID(e.ID).String(), WorkspaceID: monoflake.ID(e.WorkspaceID).String(),
		URL: e.URL, Description: e.Description, Events: events, Enabled: e.Enabled,
		DisabledReason: e.DisabledReason, FailingSince: e.FailingSince, LastDeliveryAt: e.LastDeliveryAt,
		LastStatus: e.LastStatus, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, Secret: e.Secret,
		PreviousSecretExpiresAt: e.PrevSecretUntil,
	}
}

// FromWebhookEntityToHTTPResponse answers with one webhook.
func FromWebhookEntityToHTTPResponse(e entity.Webhook) []byte {
	b, _ := json.Marshal(view.WebhookResponse{Webhook: fromWebhookEntityToView(e)})
	return b
}

// FromWebhookEntitiesToHTTPResponse answers with a workspace's webhooks.
func FromWebhookEntitiesToHTTPResponse(es []entity.Webhook) []byte {
	out := make([]view.Webhook, len(es))
	for i, e := range es {
		out[i] = fromWebhookEntityToView(e)
	}
	b, _ := json.Marshal(view.ListWebhooksResponse{Webhooks: out})
	return b
}

// FromWebhookEventTypeEntitiesToHTTPResponse answers with the events a
// webhook may be sent.
func FromWebhookEventTypeEntitiesToHTTPResponse(es []entity.WebhookEventType) []byte {
	out := make([]view.WebhookEventType, len(es))
	for i, e := range es {
		out[i] = view.WebhookEventType{Type: e.Type, Description: e.Description}
	}
	b, _ := json.Marshal(view.WebhookEventTypesResponse{EventTypes: out})
	return b
}

func fromWebhookDeliveryEntityToView(e entity.WebhookDelivery) view.WebhookDelivery {
	hist := make([]view.WebhookAttempt, len(e.History))
	for i, a := range e.History {
		hist[i] = view.WebhookAttempt{At: a.At, ResponseStatus: a.Status, DurationMs: a.DurationMs, Error: a.Error}
	}
	payload := json.RawMessage(e.Payload)
	if !json.Valid(payload) {
		payload = json.RawMessage("null")
	}
	return view.WebhookDelivery{
		ID: monoflake.ID(e.ID).String(), MessageID: e.MessageID, EventType: e.EventType, CreatedAt: e.CreatedAt,
		Status: e.Status, Attempts: e.Attempts, NextAttemptAt: e.NextAttemptAt, ResponseStatus: e.ResponseStatus,
		ResponseBody: e.ResponseBody, Error: e.Error, DurationMs: e.DurationMs, Payload: payload, History: hist,
	}
}

// FromWebhookDeliveryEntityToHTTPResponse answers with one delivery.
func FromWebhookDeliveryEntityToHTTPResponse(e entity.WebhookDelivery) []byte {
	b, _ := json.Marshal(view.WebhookDeliveryResponse{Delivery: fromWebhookDeliveryEntityToView(e)})
	return b
}

// FromWebhookDeliveryEntitiesToHTTPResponse answers with a page of a
// webhook's log.
func FromWebhookDeliveryEntitiesToHTTPResponse(es []entity.WebhookDelivery) []byte {
	out := make([]view.WebhookDelivery, len(es))
	for i, e := range es {
		out[i] = fromWebhookDeliveryEntityToView(e)
	}
	b, _ := json.Marshal(view.ListWebhookDeliveriesResponse{Deliveries: out})
	return b
}

// FromTaskEntityToWebhookView is a task as an event's data carries it: as
// the REST API returns it, without its conversation, which the event of a
// message carries on its own.
func FromTaskEntityToWebhookView(t entity.Task) view.Task {
	t.Messages, t.ToolCalls = nil, nil
	return FromEntityTaskToView(t)
}

// FromWorkspaceEntityToWebhookView is a workspace as an event's data carries
// it: without its icon, an image, and its MCP URL, which is the agent's.
func FromWorkspaceEntityToWebhookView(w entity.Workspace) view.Workspace {
	v := fromEntityWorkspaceToView(w, "")
	v.Icon = ""
	return v
}

// FromMessageEntityToWebhookView is a task's message as an event's data
// carries it.
func FromMessageEntityToWebhookView(m entity.Message) view.Message {
	return fromEntityMessagesToView([]entity.Message{m})[0]
}

// FromPanoDocEntityToWebhookView is a Pano doc as an event's data carries
// it: its row, without the markdown, which a reader fetches.
func FromPanoDocEntityToWebhookView(d entity.PanoDoc) view.PanoDoc {
	d.Markdown = ""
	return fromEntityPanoDocToView(d)
}
