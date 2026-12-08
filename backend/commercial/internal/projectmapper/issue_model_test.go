// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectmapper

import (
	"testing"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
)

// Statuses and history actions map by name, both ways, and anything else
// maps to unknown.
func TestIssueEnumsMapByName(t *testing.T) {
	for s := projectentity.IssueStatusUnknown; s <= projectentity.IssueStatusRejected+1; s++ {
		m := FromIssueStatusEntityToModel(s)
		if m.String() != s.String() || FromIssueStatusModelToEntity(m).String() != s.String() {
			t.Errorf("status %v maps to %v and back to %v", s, m, FromIssueStatusModelToEntity(m))
		}
	}
	if got := FromIssueStatusModelToEntity(projectmodel.IssueStatusRejected + 1); got != projectentity.IssueStatusUnknown {
		t.Errorf("an unknown stored status maps to %v", got)
	}
	for a := projectmodel.IssueActionUnknown; a <= projectmodel.IssueActionEdited+1; a++ {
		if e := FromIssueActionModelToEntity(a); e.String() != a.String() {
			t.Errorf("action %v maps to %v", a, e)
		}
	}
	for src := projectmodel.IssueLinkSourceUnknown; src <= projectmodel.IssueLinkSourceAuto+1; src++ {
		if e := FromIssueLinkSourceModelToEntity(src); e.String() != src.String() {
			t.Errorf("source %v maps to %v", src, e)
		}
	}
	if got := FromIssueStatusEntitiesToModels([]projectentity.IssueStatus{projectentity.IssueStatusOngoing}); len(got) != 1 || got[0] != projectmodel.IssueStatusOngoing {
		t.Errorf("statuses map to %v", got)
	}
	if got := FromIssuePriorityEntitiesToModels([]projectentity.IssuePriority{projectentity.IssuePriorityHigh}); len(got) != 1 || got[0].String() != "high" {
		t.Errorf("priorities map to %v", got)
	}
}
