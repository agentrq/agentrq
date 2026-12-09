// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package webhook

import (
	"encoding/json"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/mustafaturan/monoflake"
)

func idString(id int64) string { return monoflake.ID(id).String() }

func statusName(s int16) string {
	switch s {
	case model.WebhookDeliveryPending:
		return "pending"
	case model.WebhookDeliverySucceeded:
		return "succeeded"
	case model.WebhookDeliveryFailed:
		return "failed"
	}
	return ""
}

func toEntity(w model.Webhook) entity.Webhook {
	var events []string
	_ = json.Unmarshal([]byte(w.Events), &events) // written by apply, a JSON list
	out := entity.Webhook{
		ID: w.ID, WorkspaceID: w.WorkspaceID, URL: w.URL, Description: w.Description, Events: events,
		Enabled: w.Enabled, DisabledReason: w.DisabledReason, FailingSince: w.FailingSince,
		LastDeliveryAt: w.LastDeliveryAt, LastStatus: statusName(w.LastStatus),
		CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
	if w.PrevSecret != "" {
		out.PrevSecretUntil = w.PrevSecretUntil
	}
	return out
}

func toDeliveryEntity(d model.WebhookDelivery) entity.WebhookDelivery {
	var hist []model.WebhookAttempt
	_ = json.Unmarshal([]byte(d.History), &hist) // written by finish, a JSON list
	attempts := make([]entity.WebhookAttempt, len(hist))
	for i, a := range hist {
		attempts[i] = entity.WebhookAttempt{At: a.At, Status: int(a.Status), DurationMs: int(a.DurationMs), Error: a.Error}
	}
	out := entity.WebhookDelivery{
		ID: d.ID, MessageID: d.MessageID, EventType: d.EventType, CreatedAt: d.CreatedAt,
		Status: statusName(d.Status), Attempts: int(d.Attempts), ResponseStatus: int(d.ResponseStatus),
		ResponseBody: d.ResponseBody, Error: d.Error, DurationMs: int(d.DurationMs),
		Payload: string(d.Payload), History: attempts,
	}
	if d.Status == model.WebhookDeliveryPending {
		next := d.NextAttemptAt
		out.NextAttemptAt = &next
	}
	return out
}

// envelope is a message's body as Standard Webhooks writes one.
func envelope(typ string, at time.Time, data any) ([]byte, error) {
	return json.Marshal(struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Data      any       `json:"data"`
	}{typ, at.UTC(), data})
}

func actorName(a entity.Actor) string {
	switch a {
	case entity.ActorHuman:
		return "human"
	case entity.ActorAgent:
		return "agent"
	case entity.ActorExtension:
		return "extension"
	case entity.ActorHook:
		return "hook"
	}
	return "system"
}
