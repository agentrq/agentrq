// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"time"
)

// Webhook is an endpoint a workspace sends its events to.
type Webhook struct {
	ID          string   `json:"id"`
	WorkspaceID string   `json:"workspaceId"`
	URL         string   `json:"url"`
	Description string   `json:"description"`
	Events      []string `json:"events"`
	Enabled     bool     `json:"enabled"`
	// DisabledReason is "failing" for a webhook the server turned off.
	DisabledReason string     `json:"disabledReason,omitempty"`
	FailingSince   *time.Time `json:"failingSince,omitempty"`
	LastDeliveryAt *time.Time `json:"lastDeliveryAt,omitempty"`
	LastStatus     string     `json:"lastStatus,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	// Secret is the signing secret, only in the answer to a create, a
	// rotation or a reveal.
	Secret string `json:"secret,omitempty"`
	// PreviousSecretExpiresAt is when the secret a rotation replaced stops
	// signing deliveries.
	PreviousSecretExpiresAt *time.Time `json:"previousSecretExpiresAt,omitempty"`
}

// WebhookRequest creates a webhook, or changes the fields it sets.
type WebhookRequest struct {
	URL         *string   `json:"url"`
	Description *string   `json:"description"`
	Events      *[]string `json:"events"`
	Enabled     *bool     `json:"enabled"`
}

// WebhookResponse is one webhook.
type WebhookResponse struct {
	Webhook Webhook `json:"webhook"`
}

// ListWebhooksResponse is a workspace's webhooks.
type ListWebhooksResponse struct {
	Webhooks []Webhook `json:"webhooks"`
}

// WebhookEventType is an event a webhook may be sent.
type WebhookEventType struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// WebhookEventTypesResponse lists the events a webhook may be sent.
type WebhookEventTypesResponse struct {
	EventTypes []WebhookEventType `json:"eventTypes"`
}

// WebhookDelivery is one event sent to a webhook, and how it went.
type WebhookDelivery struct {
	ID string `json:"id"`
	// MessageID is the webhook-id header the receiver deduplicates by.
	MessageID string    `json:"messageId"`
	EventType string    `json:"eventType"`
	CreatedAt time.Time `json:"createdAt"`
	// Status is "pending", "succeeded" or "failed".
	Status         string     `json:"status"`
	Attempts       int        `json:"attempts"`
	NextAttemptAt  *time.Time `json:"nextAttemptAt,omitempty"`
	ResponseStatus int        `json:"responseStatus"`
	ResponseBody   string     `json:"responseBody"`
	Error          string     `json:"error"`
	DurationMs     int        `json:"durationMs"`
	// Payload is the body sent.
	Payload json.RawMessage  `json:"payload"`
	History []WebhookAttempt `json:"history"`
}

// WebhookAttempt is one attempt of a delivery.
type WebhookAttempt struct {
	At             time.Time `json:"at"`
	ResponseStatus int       `json:"responseStatus"`
	DurationMs     int       `json:"durationMs"`
	Error          string    `json:"error,omitempty"`
}

// WebhookDeliveryResponse is one delivery.
type WebhookDeliveryResponse struct {
	Delivery WebhookDelivery `json:"delivery"`
}

// ListWebhookDeliveriesResponse is a page of a webhook's log.
type ListWebhookDeliveriesResponse struct {
	Deliveries []WebhookDelivery `json:"deliveries"`
}
