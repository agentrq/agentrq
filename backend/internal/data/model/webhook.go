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
	WorkspaceID int64  `gorm:"not null;index:idx_addon_webhook_webhooks_workspace_id"`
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
	// LastStatus is the last attempt's outcome.
	LastStatus int16 `gorm:"not null"`
}

// A webhook's LastStatus; 0 before its first attempt. Appended, never
// renumbered: the value is stored. 1 is retired.
const (
	WebhookDeliverySucceeded int16 = 2
	WebhookDeliveryFailed    int16 = 3
)

// WebhookDelivery is one event sent to one webhook, kept for its log. The
// message itself rides in its queue job until the last attempt and is never
// stored here.
type WebhookDelivery struct {
	// The webhook-id header is msg_ and this id in base62. A webhook's log is
	// read newest first, by id.
	ID        int64 `gorm:"primaryKey;autoIncrement:false;index:idx_addon_webhook_webhook_deliveries_webhook_id_id,priority:2"`
	WebhookID int64 `gorm:"not null;index:idx_addon_webhook_webhook_deliveries_webhook_id_id,priority:1"`
	// EventType is the event's code in the webhook package's catalogue.
	EventType int16 `gorm:"not null"`
	// Status is the last attempt's HTTP status, WebhookDeliveryNotSent before
	// one, or WebhookDeliveryNoAnswer when there was no answer.
	Status    int16     `gorm:"not null"`
	CreatedAt time.Time `gorm:"not null;index:idx_addon_webhook_webhook_deliveries_created_at"`
}

// A delivery's Status when it holds no HTTP status.
const (
	WebhookDeliveryNotSent  int16 = 0
	WebhookDeliveryNoAnswer int16 = -1
)

// Webhooks are an add-on: an add-on's tables are addon_<add-on>_<table>.

// TableName is the webhooks' table.
func (Webhook) TableName() string { return "addon_webhook_webhooks" }

// TableName is the delivery log's table.
func (WebhookDelivery) TableName() string { return "addon_webhook_webhook_deliveries" }
