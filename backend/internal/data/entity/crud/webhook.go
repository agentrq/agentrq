// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// Webhook is an endpoint a workspace sends its events to.
type Webhook struct {
	ID             int64
	WorkspaceID    int64
	URL            string
	Description    string
	Events         []string
	Enabled        bool
	DisabledReason string
	FailingSince   *time.Time
	LastDeliveryAt *time.Time
	// LastStatus is the last delivery's: "pending", "succeeded", "failed",
	// or empty before the first.
	LastStatus string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	// Secret is set only when it is asked for: on create, on rotation and
	// when revealed.
	Secret string
	// PrevSecretUntil is when the secret a rotation replaced stops being
	// signed with.
	PrevSecretUntil *time.Time
}

// WebhookRequest creates a webhook, or changes the fields it sets.
type WebhookRequest struct {
	URL         *string
	Description *string
	Events      *[]string
	Enabled     *bool
}

// WebhookDelivery is one event sent to a webhook, and how it went.
type WebhookDelivery struct {
	ID             int64
	MessageID      string
	EventType      string
	CreatedAt      time.Time
	Status         string
	Attempts       int
	NextAttemptAt  *time.Time
	ResponseStatus int
	ResponseBody   string
	Error          string
	DurationMs     int
	Payload        string
	History        []WebhookAttempt
}

// WebhookAttempt is one attempt of a delivery.
type WebhookAttempt struct {
	At         time.Time
	Status     int
	DurationMs int
	Error      string
}

// WebhookEventType is an event a webhook may be sent.
type WebhookEventType struct {
	Type        string
	Description string
}

// WebhookError is a request a webhook cannot take: Message says why.
type WebhookError struct {
	Message string
	// Throttled is a request over a rate limit.
	Throttled bool
}

func (e *WebhookError) Error() string { return e.Message }
