// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromHTTPRequestToWebhookRequestEntity(t *testing.T) {
	read := func(body string) *entity.WebhookRequest {
		return mapRequest(t, "/", jsonRequest("/", body), FromHTTPRequestToWebhookRequestEntity)
	}
	if got := read(`not json`); got != nil {
		t.Errorf("invalid body = %+v, want nil", got)
	}
	got := read(`{"url":"https://x.test/h","description":"d","events":["task.created"],"enabled":false}`)
	if got == nil || got.URL == nil || *got.URL != "https://x.test/h" || got.Description == nil || *got.Description != "d" ||
		got.Events == nil || len(*got.Events) != 1 || (*got.Events)[0] != "task.created" || got.Enabled == nil || *got.Enabled {
		t.Errorf("full body = %+v", got)
	}
	got = read(`{}`)
	if got == nil || got.URL != nil || got.Description != nil || got.Events != nil || got.Enabled != nil {
		t.Errorf("empty body = %+v", got)
	}
}

func TestFromWebhookEntityToHTTPResponse(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	until := at.Add(time.Hour)
	w := entity.Webhook{
		ID: 1, WorkspaceID: 2, URL: "https://x.test/h", Description: "d", Events: []string{"*"}, Enabled: false,
		DisabledReason: "failing", FailingSince: &at, LastDeliveryAt: &at, LastStatus: "failed",
		CreatedAt: at, UpdatedAt: at, Secret: "whsec_x", PrevSecretUntil: &until,
	}
	want := `{"webhook":{"id":"00000000001","workspaceId":"00000000002","url":"https://x.test/h","description":"d","events":["*"],"enabled":false,` +
		`"disabledReason":"failing","failingSince":"2026-12-01T10:00:00Z","lastDeliveryAt":"2026-12-01T10:00:00Z","lastStatus":"failed",` +
		`"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z","secret":"whsec_x","previousSecretExpiresAt":"2026-12-01T11:00:00Z"}}`
	if got := string(FromWebhookEntityToHTTPResponse(w)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	// No events is an empty list, never null; the optional fields are left out.
	want = `{"webhooks":[{"id":"00000000003","workspaceId":"00000000002","url":"","description":"","events":[],"enabled":true,` +
		`"createdAt":"0001-01-01T00:00:00Z","updatedAt":"0001-01-01T00:00:00Z"}]}`
	if got := string(FromWebhookEntitiesToHTTPResponse([]entity.Webhook{{ID: 3, WorkspaceID: 2, Enabled: true}})); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := string(FromWebhookEntitiesToHTTPResponse(nil)); got != `{"webhooks":[]}` {
		t.Errorf("none = %s", got)
	}
}

func TestFromWebhookEventTypeEntitiesToHTTPResponse(t *testing.T) {
	got := string(FromWebhookEventTypeEntitiesToHTTPResponse([]entity.WebhookEventType{{Type: "task.created", Description: "A task was created"}}))
	if want := `{"eventTypes":[{"type":"task.created","description":"A task was created"}]}`; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := string(FromWebhookEventTypeEntitiesToHTTPResponse(nil)); got != `{"eventTypes":[]}` {
		t.Errorf("none = %s", got)
	}
}

func TestFromWebhookDeliveryEntityToHTTPResponse(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	next := at.Add(time.Minute)
	d := entity.WebhookDelivery{
		ID: 5, MessageID: "msg_1", EventType: "task.created", CreatedAt: at, Status: "pending", Attempts: 1,
		NextAttemptAt: &next, ResponseStatus: 500, ResponseBody: "oops", Error: "status 500", DurationMs: 12,
		Payload: `{"a":1}`,
		History: []entity.WebhookAttempt{{At: at, Status: 500, DurationMs: 12, Error: "status 500"}, {At: next, Status: 200, DurationMs: 3}},
	}
	want := `{"delivery":{"id":"00000000005","messageId":"msg_1","eventType":"task.created","createdAt":"2026-12-01T10:00:00Z",` +
		`"status":"pending","attempts":1,"nextAttemptAt":"2026-12-01T10:01:00Z","responseStatus":500,"responseBody":"oops",` +
		`"error":"status 500","durationMs":12,"payload":{"a":1},"history":[` +
		`{"at":"2026-12-01T10:00:00Z","responseStatus":500,"durationMs":12,"error":"status 500"},` +
		`{"at":"2026-12-01T10:01:00Z","responseStatus":200,"durationMs":3}]}}`
	if got := string(FromWebhookDeliveryEntityToHTTPResponse(d)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	// A payload that is not JSON is null; no history is an empty list.
	var out struct {
		Deliveries []struct {
			Payload       json.RawMessage `json:"payload"`
			History       []any           `json:"history"`
			NextAttemptAt *string         `json:"nextAttemptAt"`
		} `json:"deliveries"`
	}
	body := FromWebhookDeliveryEntitiesToHTTPResponse([]entity.WebhookDelivery{{ID: 6, Payload: "not json"}})
	if err := json.Unmarshal(body, &out); err != nil || len(out.Deliveries) != 1 {
		t.Fatalf("%s: %v", body, err)
	}
	if got := out.Deliveries[0]; string(got.Payload) != "null" || got.History == nil || len(got.History) != 0 || got.NextAttemptAt != nil {
		t.Errorf("bare delivery = %s", body)
	}
	if got := string(FromWebhookDeliveryEntitiesToHTTPResponse(nil)); got != `{"deliveries":[]}` {
		t.Errorf("none = %s", got)
	}
}

func TestWebhookEventViews(t *testing.T) {
	task := entity.Task{
		ID: 1, WorkspaceID: 2, Title: "t",
		Messages:  []entity.Message{{ID: 3, Text: "hi"}},
		ToolCalls: []entity.ToolCall{{ID: 4, ToolName: "x"}},
	}
	tv := FromTaskEntityToWebhookView(task)
	if tv.ID != b62(1) || tv.Title != "t" || len(tv.Messages) != 0 || len(tv.ToolCalls) != 0 {
		t.Errorf("task view = %+v", tv)
	}
	if len(task.Messages) != 1 || len(task.ToolCalls) != 1 {
		t.Error("the caller's task lost its conversation")
	}

	wv := FromWorkspaceEntityToWebhookView(entity.Workspace{ID: 2, Name: "ws", Icon: "data:image/png;base64,AA=="})
	if wv.ID != b62(2) || wv.Name != "ws" || wv.Icon != "" || wv.MCPURL != "" {
		t.Errorf("workspace view = %+v", wv)
	}

	mv := FromMessageEntityToWebhookView(entity.Message{ID: 3, TaskID: 1, Text: "hi", Sender: "human"})
	if mv.ID != b62(3) || mv.TaskID != b62(1) || mv.Text != "hi" || mv.Sender != "human" {
		t.Errorf("message view = %+v", mv)
	}

	pv := FromPanoDocEntityToWebhookView(entity.PanoDoc{ID: 7, Title: "doc", Markdown: "# body", CreatedByWorkspaceID: 2})
	if pv.ID != b62(7) || pv.Title != "doc" || pv.Markdown != "" {
		t.Errorf("pano view = %+v", pv)
	}
}

func TestFromErrorToHTTPResponseAnswersAWebhookError(t *testing.T) {
	body, status := FromErrorToHTTPResponse(&entity.WebhookError{Message: "x"})
	if status != http.StatusUnprocessableEntity || string(body) != `{"error":{"message":"x","code":422}}` {
		t.Errorf("got %d %s", status, body)
	}
}

func TestFromErrorToHTTPResponseAnswersAThrottledCheck(t *testing.T) {
	if _, status := FromErrorToHTTPResponse(&entity.WebhookError{Message: "x", Throttled: true}); status != http.StatusTooManyRequests {
		t.Errorf("got %d", status)
	}
}
