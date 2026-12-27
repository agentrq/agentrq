// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicHandlingASlackRequestIsRecovered(t *testing.T) {
	post := func(h http.Handler, contentType, body string) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Errorf("status = %d", w.Code)
		}
	}
	recoverytest.Want(t, "[slack/events] handling an event", func() {
		post(eventsHandler(acceptAll{}, nil, nil, &sync.WaitGroup{}), "application/json", `{"type":"event_callback"}`)
	})
	recoverytest.Want(t, "[slack/interactions] handling an action", func() {
		post(interactionsHandler(acceptAll{}, nil, &sync.WaitGroup{}), "application/x-www-form-urlencoded",
			url.Values{"payload": {`{"type":"block_actions","actions":[{"action_id":"` + approvalPrefix + `x"}]}`}}.Encode())
	})
}
