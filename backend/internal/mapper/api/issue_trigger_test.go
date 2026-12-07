// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// The issue page says an event trigger created the issue: the view names
// the event, and leaves it out for an issue a person or an agent created.
func TestIssueNamesTheTriggerThatCreatedIt(t *testing.T) {
	if got := FromIssueEntityToView(entity.Issue{ID: 1, TriggerID: 70}).TriggerID; got != monoflake.ID(70).String() {
		t.Fatalf("triggerId = %q, want the event's id", got)
	}
	if got := FromIssueEntityToView(entity.Issue{ID: 1}).TriggerID; got != "" {
		t.Fatalf("triggerId = %q, want none", got)
	}
}
