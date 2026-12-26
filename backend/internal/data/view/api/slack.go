// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

// SlackEventEnvelope is what the events endpoint reads of the envelope Slack
// sends an event in, in Slack's own field names: the event's id, the same on
// each retry of it.
type SlackEventEnvelope struct {
	EventID string `json:"event_id"`
}

// ConnectSlackRequest is what Slack returned the person with.
type ConnectSlackRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}
