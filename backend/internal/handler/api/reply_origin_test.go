// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// mockCrudRecordsOrigin records the origin each reply reaches the
// controller with.
type mockCrudRecordsOrigin struct {
	crud.Controller
	origins []entity.Origin
}

func (m *mockCrudRecordsOrigin) ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	m.origins = append(m.origins, entity.GetOrigin(ctx))
	return &entity.ReplyToTaskResponse{Task: entity.Task{ID: req.TaskID}, MessageID: 600}, nil
}

// The pages are told which message the reply is: the task may hold a newer one.
func TestReplyToTask_TellsThePagesWhichMessage(t *testing.T) {
	bus := eventbus.New()
	ch := bus.Subscribe(1, errPathUser, errPathUser)
	app := errPathTaskApp(&handler{crud: &mockCrudRecordsOrigin{}, mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{}}, bus: bus})
	resp, body := errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/reply", `{"reply":{"text":"hi"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %s, want 200", resp.StatusCode, body)
	}
	if got := string(<-ch); !strings.Contains(got, `"type":"reply.received"`) || !strings.Contains(got, `"messageId":"`+monoflake.ID(600).String()+`"}`) {
		t.Errorf("event = %s, want a reply.received of message 600", got)
	}
}

// Replies from Slack skip the per-person limit; nothing an API client sends
// makes its reply one: no header, query or body field reaches the
// controller as Slack's origin.
func TestAnAPIReplyNeverReachesTheControllerAsFromSlack(t *testing.T) {
	m := &mockCrudRecordsOrigin{}
	h := &handler{crud: m, mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{}}, bus: eventbus.New()}
	app := fiber.New()
	app.Post("/api/v1/workspaces/:id/tasks/:taskID/reply", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.replyToTask()(c)
	})
	path := "/api/v1/workspaces/" + monoflake.ID(1).String() + "/tasks/" + monoflake.ID(7).String() + "/reply"
	for _, tc := range []struct {
		name, query, body string
		header            map[string]string
	}{
		{"plain", "", `{"reply":{"text":"hi"}}`, nil},
		{"headers", "", `{"reply":{"text":"hi"}}`, map[string]string{
			"X-Origin": "slack", "Origin": "https://slack.com", "X-Slack-Signature": "v0=abc",
			"X-Slack-Request-Timestamp": "1", "X-Slack-Retry-Num": "1", "User-Agent": "Slackbot 1.0"}},
		{"query", "?origin=slack&event_origin=4&source=slack", `{"reply":{"text":"hi"}}`, nil},
		{"body", "", `{"origin":"slack","event_origin":4,"reply":{"text":"hi","origin":"slack","sender":"slack","slackUser":"U1","slack_user":"U1"}}`, nil},
	} {
		req := httptest.NewRequest(http.MethodPost, path+tc.query, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		resp, err := app.Test(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: got %v, %v; want 200", tc.name, resp, err)
		}
	}
	if len(m.origins) != 4 {
		t.Fatalf("%d replies reached the controller, want 4", len(m.origins))
	}
	for i, o := range m.origins {
		if o == entity.OriginSlack {
			t.Errorf("reply %d reached the controller as from Slack", i)
		}
	}
}
