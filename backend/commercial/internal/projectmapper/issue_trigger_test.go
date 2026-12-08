// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
)

// The issue page says an event trigger created the issue: the view names
// the event, and leaves it out for an issue a person or an agent created.
func TestIssueNamesTheTriggerThatCreatedIt(t *testing.T) {
	if got := FromIssueEntityToView(projectentity.Issue{ID: 1, TriggerID: 70}).TriggerID; got != monoflake.ID(70).String() {
		t.Fatalf("triggerId = %q, want the event's id", got)
	}
	if got := FromIssueEntityToView(projectentity.Issue{ID: 1}).TriggerID; got != "" {
		t.Fatalf("triggerId = %q, want none", got)
	}
}
