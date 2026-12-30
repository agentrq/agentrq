// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The server's own status changes for a native agent are for a task still as it
// was read: one a person settled meanwhile is left, and reported as not moved.
func TestNativeStatusChangesLeaveASettledTask(t *testing.T) {
	ctx := context.Background()
	rec := newEntryServer(t)
	store := &fakeSessions{}
	rec.ps.SetAgentSessions(store)
	read := "notstarted"
	rec.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		return entity.Task{ID: id, Status: read}, nil
	}
	var froms []string
	rec.ps.updateStatus = func(ctx context.Context, id int64, _ string) (entity.Task, error) {
		froms = append(froms, entity.GetStatusFrom(ctx))
		return entity.Task{ID: id, Status: "rejected"}, nil
	}
	rec.ps.AttachAgentLink(&fakeLink{id: "acp1:a"})

	if err := rec.ps.MarkTaskOngoing(ctx, "acp1:a", 1); err != nil || len(store.named) != 0 {
		t.Fatalf("MarkTaskOngoing = %v, named %v", err, store.named)
	}
	read = "ongoing"
	if moved, err := rec.ps.blockOngoing(ctx, "acp1:a", 1); err != nil || moved {
		t.Fatalf("blockOngoing = %v, %v", moved, err)
	}
	if len(froms) != 2 || froms[0] != "notstarted" || froms[1] != "ongoing" {
		t.Errorf("changes made from %q", froms)
	}
}
