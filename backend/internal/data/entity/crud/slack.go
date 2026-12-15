// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

// SlackEventDelivery is one delivery of a Slack event: its EventID, the
// same on every retry of it, and, on a retry, Slack's count and reason, which
// are only logged.
type SlackEventDelivery struct {
	EventID     string
	RetryNum    int
	RetryReason string
}
