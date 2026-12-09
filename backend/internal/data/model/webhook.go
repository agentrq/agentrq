// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import "time"

// Webhook is an endpoint of a workspace's that is sent the workspace's
// events, signed as Standard Webhooks signs them.
type Webhook struct {
	ID          int64 `gorm:"primaryKey;autoIncrement:false"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	WorkspaceID int64  `gorm:"not null;index:idx_webhooks_workspace_id"`
	UserID      int64  `gorm:"not null"`
	URL         string `gorm:"type:varchar(2048);not null"`
	Description string `gorm:"type:varchar(255);not null"`
	// Events lists the event types sent, as JSON; "*" is every one.
	Events string `gorm:"type:text;not null"`
	// Secret is the signing secret, sealed; PrevSecret the one it replaced,
	// also signed with until PrevSecretUntil, so a receiver has time to
	// change it.
	Secret          string `gorm:"type:text;not null"`
	PrevSecret      string `gorm:"type:text;not null"`
	PrevSecretUntil *time.Time
	// Enabled has no default tag: GORM leaves a false out of the INSERT when
	// the column has one, and the default would win.
	Enabled bool `gorm:"not null"`
	// DisabledReason says why a webhook is off: empty when turned off by
	// hand, "failing" when its deliveries failed for a day.
	DisabledReason string `gorm:"type:varchar(32);not null"`
	// FailingSince is the first failed attempt since the last success.
	FailingSince   *time.Time
	LastDeliveryAt *time.Time
	// LastStatus is the last attempt's outcome, a delivery status.
	LastStatus int16 `gorm:"not null"`
}

// A delivery's status. Appended, never renumbered: the value is stored.
const (
	WebhookDeliveryPending   int16 = 1
	WebhookDeliverySucceeded int16 = 2
	WebhookDeliveryFailed    int16 = 3
)

// WebhookDelivery is one event sent to one webhook: its queue's state while
// it is tried, and its log afterwards.
type WebhookDelivery struct {
	// A webhook's log is read newest first, by id.
	ID        int64 `gorm:"primaryKey;autoIncrement:false;index:idx_webhook_deliveries_webhook_id_id,priority:2"`
	WebhookID int64 `gorm:"not null;index:idx_webhook_deliveries_webhook_id_id,priority:1"`
	// MessageID is the webhook-id header, the same on every attempt and on
	// a redelivery, for a receiver to drop one it has seen.
	MessageID string    `gorm:"type:varchar(64);not null"`
	EventType string    `gorm:"type:varchar(64);not null"`
	CreatedAt time.Time `gorm:"not null;index:idx_webhook_deliveries_created_at"`
	// Payload is the body sent, as it was when the event happened.
	Payload []byte `gorm:"not null"`
	Status  int16  `gorm:"not null;index:idx_webhook_deliveries_status"`
	// Attempts counts the attempts made; a worker claims the next one only
	// while it is still the count the job was queued with.
	Attempts      int16 `gorm:"not null"`
	NextAttemptAt time.Time
	// The last attempt's answer: its HTTP status, 0 when there was none,
	// the start of its body, the error and how long it took.
	ResponseStatus int32  `gorm:"not null"`
	ResponseBody   string `gorm:"type:text;not null"`
	Error          string `gorm:"type:text;not null"`
	DurationMs     int32  `gorm:"not null"`
	// History lists every attempt, as JSON WebhookAttempt.
	History string `gorm:"type:text;not null"`
}

// WebhookAttempt is one attempt of a delivery, in its history.
type WebhookAttempt struct {
	At         time.Time `json:"at"`
	Status     int32     `json:"status"`
	DurationMs int32     `json:"durationMs"`
	Error      string    `json:"error,omitempty"`
}
