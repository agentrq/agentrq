// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
)

// fakeEventIssues answers ListEventIssues with its issues, or err.
type fakeEventIssues struct {
	issues          []projectentity.Issue
	err             error
	userID, eventID int64
}

func (f *fakeEventIssues) ListEventIssues(_ context.Context, userID, eventID int64) ([]projectentity.Issue, error) {
	f.userID, f.eventID = userID, eventID
	return f.issues, f.err
}

// The extension lists the project and issue tools with their setup lines
// and the instructions' line, and an event's issues as the event's page
// lists them, without their descriptions; with no event issues it adds none.
func TestExtension(t *testing.T) {
	issues := &fakeEventIssues{issues: []projectentity.Issue{{ID: 9, Title: "Card declined", Description: "long"}}}
	e := Extension(Parts{EventIssues: issues})(nil)
	if len(e.Tools) != 2 || e.Tools[0].Name != "project" || e.Tools[1].Name != "issue" || e.Tools[0].Setup == "" || e.Tools[1].Setup == "" ||
		!strings.Contains(e.Instructions, "`project`, `issue`") {
		t.Fatalf("extension %+v", e)
	}
	got, err := e.EventIssues(context.Background(), 1, 2)
	rows, _ := got.([]projectview.Issue)
	if err != nil || len(rows) != 1 || rows[0].Title != "Card declined" || rows[0].Description != "" || issues.userID != 1 || issues.eventID != 2 {
		t.Errorf("event issues %+v, %v", got, err)
	}
	issues.err = errors.New("db down")
	if _, err := e.EventIssues(context.Background(), 1, 2); err == nil {
		t.Error("a failed read was not passed on")
	}
	if Extension(Parts{})(nil).EventIssues != nil {
		t.Error("no event issues, yet the extension lists some")
	}
}
