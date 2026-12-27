// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The supervisor's task list says a one-time task was missed, as the pages do.
func TestTaskListSaysWhatWasMissed(t *testing.T) {
	due := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Minute)
	rs := &entity.ListTasksResponse{Tasks: []entity.Task{
		{ID: 1, Status: "cron", CronSchedule: "0 9 1 1 *", CronDueAt: due.Unix()},
	}}

	got := string(FromListTasksResponseEntityToTaskListMCPResponse(rs, make([]entity.TaskReplyState, 1)))
	if want := `"missedAt":"` + due.Format(time.RFC3339) + `"`; !strings.Contains(got, want) {
		t.Errorf("want %s in %s", want, got)
	}
}
