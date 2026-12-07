// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package model

import (
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Statuses and history actions map by name, both ways, and anything else
// maps to unknown.
func TestIssueEnumsMapByName(t *testing.T) {
	for s := entity.IssueStatusUnknown; s <= entity.IssueStatusRejected+1; s++ {
		m := FromIssueStatusEntityToModel(s)
		if m.String() != s.String() || FromIssueStatusModelToEntity(m).String() != s.String() {
			t.Errorf("status %v maps to %v and back to %v", s, m, FromIssueStatusModelToEntity(m))
		}
	}
	if got := FromIssueStatusModelToEntity(model.IssueStatusRejected + 1); got != entity.IssueStatusUnknown {
		t.Errorf("an unknown stored status maps to %v", got)
	}
	for a := model.IssueActionUnknown; a <= model.IssueActionEdited+1; a++ {
		if e := FromIssueActionModelToEntity(a); e.String() != a.String() {
			t.Errorf("action %v maps to %v", a, e)
		}
	}
	for src := model.IssueLinkSourceUnknown; src <= model.IssueLinkSourceAuto+1; src++ {
		if e := FromIssueLinkSourceModelToEntity(src); e.String() != src.String() {
			t.Errorf("source %v maps to %v", src, e)
		}
	}
	if got := FromIssueStatusEntitiesToModels([]entity.IssueStatus{entity.IssueStatusOngoing}); len(got) != 1 || got[0] != model.IssueStatusOngoing {
		t.Errorf("statuses map to %v", got)
	}
	if got := FromIssuePriorityEntitiesToModels([]entity.IssuePriority{entity.IssuePriorityHigh}); len(got) != 1 || got[0].String() != "high" {
		t.Errorf("priorities map to %v", got)
	}
}
