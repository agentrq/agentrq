// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// Slack's headers on a retried event: how many times it was sent before,
// and why it is sent again, such as http_timeout.
const (
	HeaderSlackRetryNum    = "X-Slack-Retry-Num"
	HeaderSlackRetryReason = "X-Slack-Retry-Reason"
)

// FromSlackEventRequestToEntity reads a delivery of a Slack event from its
// headers and body: an empty EventID when the body names none.
func FromSlackEventRequestToEntity(header http.Header, body []byte) entity.SlackEventDelivery {
	var in view.SlackEventEnvelope
	_ = json.Unmarshal(body, &in)
	retry, _ := strconv.Atoi(header.Get(HeaderSlackRetryNum))
	return entity.SlackEventDelivery{EventID: in.EventID, RetryNum: retry, RetryReason: header.Get(HeaderSlackRetryReason)}
}
