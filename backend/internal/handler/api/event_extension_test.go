// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func eventIssuesApp(ctrl *mockEventCrud, e Extension) *fiber.App {
	app := fiber.New()
	h := &handler{crud: ctrl, extension: e}
	app.Get("/events/:id/tasks", func(c fiber.Ctx) error {
		c.Locals("user_id", aliceID)
		return h.listTasksFromEvent()(c)
	})
	return app
}

// An event's tasks list what the extension adds as its issues, asked for
// the signed-in account and the event; its failing fails the page, and
// with no extension the page lists tasks only.
func TestEventTasksListTheExtensionsIssues(t *testing.T) {
	ctrl := &mockEventCrud{
		getEventFunc: func(context.Context, entity.GetEventRequest) (*entity.GetEventResponse, error) {
			return &entity.GetEventResponse{}, nil
		},
		listTasksFromEventFunc: func(context.Context, entity.ListTasksFromEventRequest) (*entity.ListTasksFromEventResponse, error) {
			return &entity.ListTasksFromEventResponse{Tasks: []entity.Task{{ID: 99}}}, nil
		},
	}
	var asked [2]int64
	var failure error
	ext := Extension{EventIssues: func(_ context.Context, userID, eventID int64) (any, error) {
		asked = [2]int64{userID, eventID}
		return []map[string]string{{"identifier": "ENG-42"}}, failure
	}}
	resp, err := eventIssuesApp(ctrl, ext).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("listing answered %v, %v", resp, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body struct {
		Tasks  []map[string]any `json:"tasks"`
		Issues []map[string]any `json:"issues"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tasks) != 1 || len(body.Issues) != 1 || body.Issues[0]["identifier"] != "ENG-42" || asked != [2]int64{1, 100} {
		t.Errorf("the page is %s, issues asked for %v", raw, asked)
	}

	failure = errors.New("db down")
	resp, _ = eventIssuesApp(ctrl, ext).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("a failed issue read answered %d", resp.StatusCode)
	}

	resp, _ = eventIssuesApp(ctrl, Extension{}).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
	raw, _ = io.ReadAll(resp.Body)
	var only map[string]json.RawMessage
	_ = json.Unmarshal(raw, &only)
	if _, ok := only["issues"]; resp.StatusCode != http.StatusOK || ok || only["tasks"] == nil {
		t.Errorf("with no extension the page is %d %s", resp.StatusCode, raw)
	}
}
