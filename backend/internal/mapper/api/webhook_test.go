// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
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
	d := entity.WebhookDelivery{ID: 5, MessageID: "msg_00000000005", EventType: "task.created", Status: 503, CreatedAt: at}
	want := `{"delivery":{"id":"00000000005","messageId":"msg_00000000005","eventType":"task.created","status":503,"createdAt":"2026-12-01T10:00:00Z"}}`
	if got := string(FromWebhookDeliveryEntityToHTTPResponse(d)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	want = `{"deliveries":[{"id":"00000000006","messageId":"","eventType":"","status":-1,"createdAt":"0001-01-01T00:00:00Z"}]}`
	if got := string(FromWebhookDeliveryEntitiesToHTTPResponse([]entity.WebhookDelivery{{ID: 6, Status: -1}})); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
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
