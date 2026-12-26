// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Every way an agent comes to run commands without asking is on record: a
// task created so, and a trigger created so or switched. An update says so
// when it changed the switch, or wrote where an allow-all trigger is: that
// write can turn the switch back on.
func TestAllowAllIsAudited(t *testing.T) {
	t.Run("a task created with it", func(t *testing.T) {
		lines := auditLines(t)
		e := newTestController(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.idgen.EXPECT().NextID().Return(int64(42))
		e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
			return m, nil
		})
		if _, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{UserID: testUserIDStr,
			Task: entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", AllowAllCommands: true}}); err != nil {
			t.Fatal(err)
		}
		checkAuditLine(t, lines(), map[string]any{"action": "workspace.task.allow_all.update", "allow_all": true, "task_id": monoflake.ID(42).String()})
	})

	t.Run("a trigger created with it", func(t *testing.T) {
		lines := auditLines(t)
		e := newTestController(t)
		e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: 1}, nil)
		e.idgen.EXPECT().NextID().Return(int64(500))
		e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m model.EventTrigger) (model.EventTrigger, error) {
			return m, nil
		})
		if _, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
			EventID: 100, WorkspaceID: 1, Title: "t", Assignee: "agent", UserID: testUserIDStr, AllowAllCommands: true,
		}); err != nil {
			t.Fatal(err)
		}
		checkAuditLine(t, lines(), map[string]any{"action": "workspace.event_trigger.create", "allow_all": true})
	})

	for _, tc := range []struct {
		name       string
		in         int64
		by         string
		was, is    bool
		wantInLine any
	}{
		{"a trigger switched on", 1, "agent", false, true, true},
		{"a trigger switched off", 1, "agent", true, false, false},
		{"a trigger left as it was", 1, "agent", true, true, nil},
		{"a trigger moved with it", 2, "agent", true, true, true},
		{"an assignee changed with it on", 1, "human", true, true, true},
		{"an assignee changed with it off", 1, "human", false, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := auditLines(t)
			e := newTestController(t)
			e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100, WorkspaceID: tc.in, Assignee: tc.by, AllowAllCommands: tc.was}, nil)
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: 1}, nil)
			e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _, _ int64, m model.EventTrigger, _ ...string) (model.EventTrigger, error) {
				return m, nil
			})
			if _, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
				ID: 500, WorkspaceID: 1, Title: "t", Assignee: "agent", UserID: testUserIDStr, AllowAllCommands: tc.is,
			}); err != nil {
				t.Fatal(err)
			}
			checkAuditLine(t, lines(), map[string]any{"action": "workspace.event_trigger.update", "allow_all": tc.wantInLine})
		})
	}
}
