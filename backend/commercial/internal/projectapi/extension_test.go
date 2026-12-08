// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/gofiber/fiber/v3"
)

// The trigger methods of the issue controller, on the routes' fake.
func (f *fakeIssues) CreateTriggeredIssue(context.Context, projectentity.TriggeredIssueRequest) (projectentity.Issue, error) {
	return eng42(), f.err
}

func (f *fakeIssues) ListEventIssues(_ context.Context, userID, eventID int64) ([]projectentity.Issue, error) {
	f.ref = projectentity.IssueRef{UserID: userID, ID: eventID}
	return []projectentity.Issue{eng42()}, f.err
}

// The extension adds the routes, and an event's issues as its page lists
// them: without their descriptions, for the account and event asked.
func TestExtension(t *testing.T) {
	issues := &fakeIssues{}
	e := Extension(nil, issues)
	app := fiber.New()
	e.Routes(app)
	for _, path := range []string{"/teams/!/projects", "/teams/!/issues"} {
		if resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil)); err != nil || resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s answered %v, %v", path, resp, err)
		}
	}
	got, err := e.EventIssues(context.Background(), 1, 100)
	rows, _ := got.([]projectview.Issue)
	if err != nil || len(rows) != 1 || rows[0].Identifier != "ENG-42" || rows[0].Description != "" || issues.ref.UserID != 1 || issues.ref.ID != 100 {
		t.Errorf("event issues %+v, %v, asked %+v", got, err, issues.ref)
	}
	issues.err = errors.New("db down")
	if _, err := e.EventIssues(context.Background(), 1, 100); err == nil {
		t.Error("a failed read was not passed on")
	}
}
