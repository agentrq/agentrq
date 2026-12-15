// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromSlackEventRequestToEntity(t *testing.T) {
	retry := http.Header{}
	retry.Set(HeaderSlackRetryNum, "2")
	retry.Set(HeaderSlackRetryReason, "http_timeout")
	for _, tc := range []struct {
		name   string
		header http.Header
		body   string
		want   entity.SlackEventDelivery
	}{
		{"first delivery", http.Header{}, `{"type":"event_callback","event_id":"Ev1"}`, entity.SlackEventDelivery{EventID: "Ev1"}},
		{"a retry", retry, `{"event_id":"Ev1"}`, entity.SlackEventDelivery{EventID: "Ev1", RetryNum: 2, RetryReason: "http_timeout"}},
		{"no id", http.Header{}, `{"type":"event_callback"}`, entity.SlackEventDelivery{}},
		{"not JSON", http.Header{HeaderSlackRetryNum: {"x"}}, `nope`, entity.SlackEventDelivery{}},
	} {
		if got := FromSlackEventRequestToEntity(tc.header, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
