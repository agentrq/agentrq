// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/golang/mock/gomock"
)

// ── isValidResourceName ──────────────────────────────────────────────────────────

func TestIsValidEventName(t *testing.T) {
	valid := []string{"a", "abc", "a1", "a_b", "task_done", "a" + repeat("b", 128)}
	for _, n := range valid {
		if !isValidResourceName(n) {
			t.Errorf("expected %q to be valid", n)
		}
	}
	invalid := []string{
		"", "A", "1abc", "_abc", "abc-def", "abc def",
		"a" + repeat("b", 129), // 130 chars total — over limit
	}
	for _, n := range invalid {
		if isValidResourceName(n) {
			t.Errorf("expected %q to be invalid", n)
		}
	}
}

func repeat(s string, n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = s[0]
	}
	return string(out)
}

// ── CreateEvent ───────────────────────────────────────────────────────────────

func TestCreateEvent_Success(t *testing.T) {
	e := newTestController(t)
	now := time.Now()
	created := model.Event{ID: 100, UserID: testUserID, Name: "deploy_done", CreatedAt: now, UpdatedAt: now}

	e.idgen.EXPECT().NextID().Return(int64(100))
	e.repo.EXPECT().CreateEvent(gomock.Any(), gomock.Any()).Return(created, nil)

	resp, err := e.controller.CreateEvent(context.Background(), entity.CreateEventRequest{
		UserID: testUserIDStr,
		Name:   "deploy_done",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Event.ID != 100 {
		t.Errorf("expected ID 100, got %d", resp.Event.ID)
	}
}

func TestCreateEvent_InvalidName(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.CreateEvent(context.Background(), entity.CreateEventRequest{
		UserID: testUserIDStr,
		Name:   "invalid-name",
	})
	if !errors.Is(err, ErrInvalidEventName) {
		t.Errorf("expected ErrInvalidEventName, got %v", err)
	}
}

func TestCreateEvent_EmptyName(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.CreateEvent(context.Background(), entity.CreateEventRequest{
		UserID: testUserIDStr,
		Name:   "",
	})
	if err == nil {
		t.Error("expected error for empty name")
	}
}

func TestCreateEvent_InvalidUserID(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.CreateEvent(context.Background(), entity.CreateEventRequest{
		UserID: "",
		Name:   "valid_name",
	})
	if err == nil {
		t.Error("expected error for invalid userID")
	}
}

// ── GetEvent ──────────────────────────────────────────────────────────────────

func TestGetEvent_Success(t *testing.T) {
	e := newTestController(t)
	now := time.Now()
	m := model.Event{ID: 200, UserID: testUserID, Name: "code_done", CreatedAt: now}

	e.repo.EXPECT().GetEvent(gomock.Any(), int64(200), testUserID).Return(m, nil)

	resp, err := e.controller.GetEvent(context.Background(), entity.GetEventRequest{
		ID:     200,
		UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Event.Name != "code_done" {
		t.Errorf("expected name code_done, got %s", resp.Event.Name)
	}
}

func TestGetEvent_NotFound(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(999), testUserID).Return(model.Event{}, base.ErrNotFound)

	_, err := e.controller.GetEvent(context.Background(), entity.GetEventRequest{
		ID:     999,
		UserID: testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for missing event")
	}
}

// ── ListEvents ────────────────────────────────────────────────────────────────

func TestListEvents_Success(t *testing.T) {
	e := newTestController(t)
	models := []model.Event{
		{ID: 1, UserID: testUserID, Name: "event_a"},
		{ID: 2, UserID: testUserID, Name: "event_b"},
		{ID: 3, UserID: testUserID, Name: "event_c"},
	}
	e.repo.EXPECT().ListEventsByUser(gomock.Any(), testUserID).Return(models, nil)
	// Two triggers on event 1, one on event 2.
	e.repo.EXPECT().ListEventTriggerEventIDsByUser(gomock.Any(), testUserID).Return([]int64{1, 2, 1}, nil)
	// Workflow 7 starts on event 1, workflow 8 has no start event yet.
	e.repo.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return([]model.Workflow{{ID: 7, StartEventID: 1}, {ID: 8}}, nil)
	// Workflow 7 names event 1 again in a step, and event 2 as the event
	// that step fires; workflow 8's step is on event 2 and fires nothing.
	e.repo.EXPECT().ListWorkflowStepLinksByUser(gomock.Any(), testUserID).Return([]model.WorkflowStep{
		{WorkflowID: 7, EventID: 1, EmitEventID: 2},
		{WorkflowID: 7, EventID: 1},
		{WorkflowID: 8, EventID: 2},
	}, nil)

	resp, err := e.controller.ListEvents(context.Background(), entity.ListEventsRequest{UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Events) != 3 {
		t.Errorf("expected 3 events, got %d", len(resp.Events))
	}
	// A workflow counts once however often it names an event; no event is
	// counted for a workflow without a start event or a step firing nothing.
	want := map[int64]entity.EventUses{1: {Triggers: 2, Workflows: 1}, 2: {Triggers: 1, Workflows: 2}}
	if !reflect.DeepEqual(resp.Uses, want) {
		t.Errorf("uses = %+v, want %+v", resp.Uses, want)
	}
}

func TestListEvents_CountsFail(t *testing.T) {
	boom := errors.New("db down")
	for _, tc := range []struct {
		name string
		mock func(r *mock_repo.MockRepository)
	}{
		{"triggers", func(r *mock_repo.MockRepository) {
			r.EXPECT().ListEventTriggerEventIDsByUser(gomock.Any(), testUserID).Return(nil, boom)
		}},
		{"workflows", func(r *mock_repo.MockRepository) {
			r.EXPECT().ListEventTriggerEventIDsByUser(gomock.Any(), testUserID).Return(nil, nil)
			r.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return(nil, boom)
		}},
		{"steps", func(r *mock_repo.MockRepository) {
			r.EXPECT().ListEventTriggerEventIDsByUser(gomock.Any(), testUserID).Return(nil, nil)
			r.EXPECT().ListWorkflowsByUser(gomock.Any(), testUserID).Return(nil, nil)
			r.EXPECT().ListWorkflowStepLinksByUser(gomock.Any(), testUserID).Return(nil, boom)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().ListEventsByUser(gomock.Any(), testUserID).Return([]model.Event{{ID: 1}}, nil)
			tc.mock(e.repo)
			if _, err := e.controller.ListEvents(context.Background(), entity.ListEventsRequest{UserID: testUserIDStr}); !errors.Is(err, boom) {
				t.Errorf("expected the repository error, got %v", err)
			}
		})
	}
}

// ── DeleteEvent ───────────────────────────────────────────────────────────────

func TestDeleteEvent_Success(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteEvent(gomock.Any(), int64(100), testUserID).Return(nil)

	err := e.controller.DeleteEvent(context.Background(), entity.DeleteEventRequest{
		ID:     100,
		UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteEvent_NotFound(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteEvent(gomock.Any(), int64(999), testUserID).Return(base.ErrNotFound)

	err := e.controller.DeleteEvent(context.Background(), entity.DeleteEventRequest{
		ID:     999,
		UserID: testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for missing event")
	}
}

// ── CreateEventTrigger ────────────────────────────────────────────────────────

func TestCreateEventTrigger_Success(t *testing.T) {
	e := newTestController(t)
	now := time.Now()
	created := model.EventTrigger{
		ID: 500, EventID: 100, WorkspaceID: 1, UserID: testUserID,
		Title: "Deploy done: {{EVENT_PAYLOAD}}", Assignee: "agent",
		CreatedAt: now,
	}

	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)
	e.idgen.EXPECT().NextID().Return(int64(500))
	e.repo.EXPECT().CreateEventTrigger(gomock.Any(), gomock.Any()).Return(created, nil)

	resp, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     100,
		WorkspaceID: 1,
		Title:       "Deploy done: {{EVENT_PAYLOAD}}",
		Assignee:    "agent",
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.EventTrigger.ID != 500 {
		t.Errorf("expected ID 500, got %d", resp.EventTrigger.ID)
	}
}

func TestCreateEventTrigger_EventNotFound(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(999), testUserID).Return(model.Event{}, base.ErrNotFound)

	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     999,
		WorkspaceID: 1,
		Title:       "My trigger",
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error when event not found")
	}
}

// A fork is deleted by its merge, and every trigger into it with it, so none
// may be a trigger's workspace, on create or on update.
func TestEventTrigger_ForkWorkspaceRefused(t *testing.T) {
	fork := model.Workspace{ID: 99, Name: "doc-fork001", ForkOfID: 1}

	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(99), testUserID).Return(fork, nil)
	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID: 100, WorkspaceID: 99, Title: "My trigger", UserID: testUserIDStr,
	})
	var forkErr *entity.ForkError
	if !errors.As(err, &forkErr) || !errors.Is(err, entity.ErrForkTarget) {
		t.Fatalf("create: err = %v, want a ForkError of ErrForkTarget", err)
	}
	if want := `"doc-fork001" is a workspace fork, which a merge deletes: pick its parent or another workspace`; forkErr.Message != want {
		t.Errorf("create: message = %q, want %q", forkErr.Message, want)
	}

	e = newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(50), testUserID).Return(model.EventTrigger{ID: 50, EventID: 100, WorkspaceID: 1}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(99), testUserID).Return(fork, nil)
	_, err = e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID: 50, WorkspaceID: 99, Title: "My trigger", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrForkTarget) {
		t.Fatalf("update: err = %v, want ErrForkTarget", err)
	}
}

func TestCreateEventTrigger_WorkspaceNotOwned(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(99), testUserID).Return(model.Workspace{}, base.ErrNotFound)

	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     100,
		WorkspaceID: 99,
		Title:       "My trigger",
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for unowned workspace")
	}
}

func TestCreateEventTrigger_InvalidCron(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)

	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:      100,
		WorkspaceID:  1,
		Title:        "My trigger",
		CronSchedule: "*/5 * * * *", // sub-hourly — rejected
		UserID:       testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for invalid cron schedule")
	}
	// The trigger path delegates to the shared schedule.ValidateCronGranularity
	// (same guardrail as the MCP server and task paths); assert we get its
	// granularity error rather than any other validation failure.
	if !strings.Contains(err.Error(), "granularity too fine") {
		t.Errorf("expected granularity error, got %v", err)
	}
}

func TestCreateEventTrigger_EmptyTitle(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)

	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     100,
		WorkspaceID: 1,
		Title:       "",
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for empty title")
	}
}

func TestCreateEventTrigger_InvalidUserID(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     100,
		WorkspaceID: 1,
		Title:       "My trigger",
		UserID:      "",
	})
	if err == nil {
		t.Error("expected error for invalid userID")
	}
}

func TestCreateEventTrigger_EmitEventNotOwned(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(100), testUserID).Return(model.Event{ID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(999), testUserID).Return(model.Event{}, base.ErrNotFound)

	_, err := e.controller.CreateEventTrigger(context.Background(), entity.CreateEventTriggerRequest{
		EventID:     100,
		WorkspaceID: 1,
		Title:       "My trigger",
		EmitEventID: 999,
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error when emit event not owned by user")
	}
}

// ── UpdateEventTrigger ────────────────────────────────────────────────────────

func TestUpdateEventTrigger_Success(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100}, nil)
	now := time.Now()
	updated := model.EventTrigger{
		ID: 500, EventID: 100, WorkspaceID: 1, UserID: testUserID,
		Title: "Updated title", Assignee: "agent", UpdatedAt: now,
	}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)
	e.repo.EXPECT().UpdateEventTrigger(gomock.Any(), int64(500), testUserID, gomock.Any(), gomock.Any()).Return(updated, nil)

	resp, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          500,
		WorkspaceID: 1,
		Title:       "Updated title",
		Assignee:    "agent",
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.EventTrigger.Title != "Updated title" {
		t.Errorf("expected title 'Updated title', got %s", resp.EventTrigger.Title)
	}
}

// A trigger that is not the user's is not found, before anything is checked.
func TestUpdateEventTrigger_NotFound(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(999), testUserID).Return(model.EventTrigger{}, base.ErrNotFound)

	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          999,
		WorkspaceID: 1,
		Title:       "My trigger",
		UserID:      testUserIDStr,
	})
	if !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a missing trigger: %v", err)
	}
}

func TestUpdateEventTrigger_WorkspaceNotOwned(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(99), testUserID).Return(model.Workspace{}, base.ErrNotFound)

	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          500,
		WorkspaceID: 99,
		Title:       "My trigger",
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for unowned workspace")
	}
}

func TestUpdateEventTrigger_InvalidCron(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)

	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:           500,
		WorkspaceID:  1,
		Title:        "My trigger",
		CronSchedule: "*/5 * * * *", // sub-hourly — rejected
		UserID:       testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for invalid cron schedule")
	}
	if !strings.Contains(err.Error(), "granularity too fine") {
		t.Errorf("expected granularity error, got %v", err)
	}
}

func TestUpdateEventTrigger_EmptyTitle(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          500,
		WorkspaceID: 1,
		Title:       "",
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for empty title")
	}
}

func TestUpdateEventTrigger_InvalidUserID(t *testing.T) {
	e := newTestController(t)
	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          500,
		WorkspaceID: 1,
		Title:       "My trigger",
		UserID:      "",
	})
	if err == nil {
		t.Error("expected error for invalid userID")
	}
}

func TestUpdateEventTrigger_EmitEventNotOwned(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(model.EventTrigger{ID: 500, EventID: 100}, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{ID: int64(1)}, nil)
	e.repo.EXPECT().GetEvent(gomock.Any(), int64(999), testUserID).Return(model.Event{}, base.ErrNotFound)

	_, err := e.controller.UpdateEventTrigger(context.Background(), entity.UpdateEventTriggerRequest{
		ID:          500,
		WorkspaceID: 1,
		Title:       "My trigger",
		EmitEventID: 999,
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Error("expected error when emit event not owned by user")
	}
}

// ── ListEventTriggers ─────────────────────────────────────────────────────────

func TestListEventTriggers_Success(t *testing.T) {
	e := newTestController(t)
	models := []model.EventTrigger{
		{ID: 1, EventID: 10, UserID: testUserID},
		{ID: 2, EventID: 10, UserID: testUserID},
	}
	e.repo.EXPECT().ListEventTriggersByEvent(gomock.Any(), int64(10), testUserID).Return(models, nil)

	resp, err := e.controller.ListEventTriggers(context.Background(), entity.ListEventTriggersRequest{
		EventID: 10,
		UserID:  testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.EventTriggers) != 2 {
		t.Errorf("expected 2 triggers, got %d", len(resp.EventTriggers))
	}
}

// ── DeleteEventTrigger ────────────────────────────────────────────────────────

func TestDeleteEventTrigger_Success(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteEventTrigger(gomock.Any(), int64(500), testUserID).Return(nil)

	err := e.controller.DeleteEventTrigger(context.Background(), entity.DeleteEventTriggerRequest{
		ID:     500,
		UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteEventTrigger_NotFound(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().DeleteEventTrigger(gomock.Any(), int64(999), testUserID).Return(base.ErrNotFound)

	err := e.controller.DeleteEventTrigger(context.Background(), entity.DeleteEventTriggerRequest{
		ID:     999,
		UserID: testUserIDStr,
	})
	if err == nil {
		t.Error("expected error for missing trigger")
	}
}

// ── ListTasksFromEvent ────────────────────────────────────────────────────────

func TestListTasksFromEvent_Success(t *testing.T) {
	e := newTestController(t)
	models := []model.Task{
		{ID: 1, TriggerID: 10, UserID: testUserID, Status: "completed"},
		{ID: 2, TriggerID: 10, UserID: testUserID, Status: "notstarted"},
	}
	e.repo.EXPECT().ListTasksByTriggerID(gomock.Any(), int64(10), testUserID).Return(models, nil)

	resp, err := e.controller.ListTasksFromEvent(context.Background(), entity.ListTasksFromEventRequest{
		EventID: 10,
		UserID:  testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Tasks) != 2 {
		t.Errorf("expected 2 tasks, got %d", len(resp.Tasks))
	}
}

func TestListTasksFromEvent_Empty(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().ListTasksByTriggerID(gomock.Any(), int64(42), testUserID).Return(nil, nil)

	resp, err := e.controller.ListTasksFromEvent(context.Background(), entity.ListTasksFromEventRequest{
		EventID: 42,
		UserID:  testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Tasks) != 0 {
		t.Errorf("expected 0 tasks, got %d", len(resp.Tasks))
	}
}

// ── GetEventTrigger ───────────────────────────────────────────────────────────

func TestGetEventTrigger_Success(t *testing.T) {
	e := newTestController(t)
	m := model.EventTrigger{ID: 500, EventID: 100, UserID: testUserID, Title: "my trigger"}
	e.repo.EXPECT().GetEventTrigger(gomock.Any(), int64(500), testUserID).Return(m, nil)

	resp, err := e.controller.GetEventTrigger(context.Background(), entity.GetEventTriggerRequest{
		ID:     500,
		UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.EventTrigger.Title != "my trigger" {
		t.Errorf("expected title 'my trigger', got %s", resp.EventTrigger.Title)
	}
}
