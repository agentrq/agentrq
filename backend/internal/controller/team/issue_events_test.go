// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// A clean-up tells the team of each issue it worked out again, one event an
// issue, naming the team; without a publisher it tells nobody.
func TestEmitIssues(t *testing.T) {
	(&controller{}).emitIssues(context.Background(), 1, 10, []int64{7})
	ev := &events{}
	(&controller{pubsub: ev}).emitIssues(context.Background(), 1, 10, []int64{7, 8})
	if len(ev.seen) != 2 {
		t.Fatalf("published %+v, want two events", ev.seen)
	}
	for i, want := range []int64{7, 8} {
		got := ev.seen[i]
		if got.Action != entity.ActionIssueSync || got.ResourceType != entity.ResourceTeamIssue || got.ResourceID != want || got.TeamID != 10 || got.UserID != 1 {
			t.Errorf("event %d is %+v, want issue %d synced in team 10", i, got, want)
		}
	}
}
