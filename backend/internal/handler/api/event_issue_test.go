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
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The issue controller's trigger methods, on the routes' fake.
func (f *fakeIssues) CreateTriggeredIssue(_ context.Context, rq entity.TriggeredIssueRequest) (entity.Issue, error) {
	return eng42(), f.err
}

func (f *fakeIssues) ListEventIssues(_ context.Context, userID, eventID int64) ([]entity.Issue, error) {
	f.ref = entity.IssueRef{UserID: userID, ID: eventID}
	return []entity.Issue{eng42()}, f.err
}

func eventIssuesApp(ctrl *mockEventCrud, issues *fakeIssues) *fiber.App {
	app := fiber.New()
	h := &handler{crud: ctrl}
	if issues != nil {
		h.issues = issues
	}
	app.Get("/events/:id/tasks", func(c fiber.Ctx) error {
		c.Locals("user_id", aliceID)
		return h.listTasksFromEvent()(c)
	})
	return app
}

func TestEventTasksListTheIssuesItsTriggersCreated(t *testing.T) {
	ctrl := &mockEventCrud{
		getEventFunc: func(context.Context, entity.GetEventRequest) (*entity.GetEventResponse, error) {
			return &entity.GetEventResponse{}, nil
		},
		listTasksFromEventFunc: func(context.Context, entity.ListTasksFromEventRequest) (*entity.ListTasksFromEventResponse, error) {
			return &entity.ListTasksFromEventResponse{Tasks: []entity.Task{{ID: 99}}}, nil
		},
	}
	issues := &fakeIssues{}
	resp, err := eventIssuesApp(ctrl, issues).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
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
	if len(body.Tasks) != 1 || len(body.Issues) != 1 || body.Issues[0]["identifier"] != "ENG-42" || body.Issues[0]["teamId"] != monoflake.ID(7).String() {
		t.Errorf("the page is %s", raw)
	}
	if _, ok := body.Issues[0]["description"]; ok {
		t.Errorf("an issue in the list carries its description: %s", raw)
	}
	if issues.ref.UserID != 1 || issues.ref.ID != 100 {
		t.Errorf("the issues were asked for %+v", issues.ref)
	}

	// The issues failing fails the page; without the issue controller it
	// lists tasks only.
	issues.err = errors.New("db down")
	resp, _ = eventIssuesApp(ctrl, issues).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
	if resp.StatusCode != http.StatusInternalServerError {
		t.Errorf("a failed issue read answered %d", resp.StatusCode)
	}
	resp, _ = eventIssuesApp(ctrl, nil).Test(httptest.NewRequest(http.MethodGet, "/events/"+testEventID+"/tasks", nil))
	raw, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(raw) != `{"tasks":[`+tasksJSON(t, raw)+`],"issues":[]}` {
		t.Errorf("without issues the page is %d %s", resp.StatusCode, raw)
	}
}

// tasksJSON is the one task in a page, as it was sent.
func tasksJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var body struct {
		Tasks []json.RawMessage `json:"tasks"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || len(body.Tasks) != 1 {
		t.Fatalf("the page is %s", raw)
	}
	return string(body.Tasks[0])
}
