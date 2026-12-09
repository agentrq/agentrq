// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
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

// WebhookDelivery is one event sent to a webhook, and how it went. Its
// message is never kept.
type WebhookDelivery struct {
	ID string `json:"id"`
	// MessageID is the webhook-id header the receiver deduplicates by.
	MessageID string `json:"messageId"`
	EventType string `json:"eventType"`
	// Status is the last attempt's HTTP status: 0 before one, -1 when there
	// was no answer.
	Status    int       `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

// WebhookDeliveryResponse is one delivery.
type WebhookDeliveryResponse struct {
	Delivery WebhookDelivery `json:"delivery"`
}

// ListWebhookDeliveriesResponse is a page of a webhook's log.
type ListWebhookDeliveriesResponse struct {
	Deliveries []WebhookDelivery `json:"deliveries"`
}
