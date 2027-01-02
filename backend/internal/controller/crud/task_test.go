// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	mock_repo "github.com/agentrq/agentrq/backend/internal/service/mocks/repository"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
	"github.com/golang-jwt/jwt/v5"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"gorm.io/datatypes"
)

// ── CreateTask ────────────────────────────────────────────────────────────────

func TestCreateTask_Success(t *testing.T) {
	e := newTestController(t)

	now := time.Now()
	created := model.Task{ID: 42, WorkspaceID: 1, Title: "My task", Status: "notstarted", CreatedAt: now, UpdatedAt: now}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(42))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(created, nil)

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "My task"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.ID != 42 {
		t.Errorf("expected task ID 42, got %d", resp.Task.ID)
	}
	if resp.Task.Status != "notstarted" {
		t.Errorf("expected status notstarted, got %s", resp.Task.Status)
	}
}

// A task the supervisor's task tool creates is put down to the account's
// supervisor workspace; with none, and for any other task, nothing is.
func TestCreateTask_BySupervisorRecordsTheSupervisorWorkspace(t *testing.T) {
	cases := []struct {
		name         string
		bySupervisor bool
		workspaces   []model.Workspace
		want         int64
	}{
		{"by the supervisor", true, []model.Workspace{{ID: 8, Name: "app"}, {ID: 9, Name: "supervisor"}}, 9},
		{"no supervisor workspace", true, []model.Workspace{{ID: 8, Name: "app"}}, 0},
		{"not by the supervisor", false, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)

			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			if tc.bySupervisor {
				e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return(tc.workspaces, nil)
			}
			e.idgen.EXPECT().NextID().Return(int64(44))
			e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
				return m, nil
			})

			resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
				UserID:       testUserIDStr,
				Task:         entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Delegated", CreatedBy: "agent"},
				BySupervisor: tc.bySupervisor,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp.Task.CreatedByWorkspaceID != tc.want {
				t.Errorf("CreatedByWorkspaceID = %d, want %d", resp.Task.CreatedByWorkspaceID, tc.want)
			}
		})
	}
}

// A task whose delegator cannot be looked up is not created at all.
func TestCreateTask_BySupervisorFailsWhenTheLookupFails(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListWorkspaces(gomock.Any(), testUserID, false).Return(nil, errors.New("database unavailable"))

	_, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID:       testUserIDStr,
		Task:         entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Delegated", CreatedBy: "agent"},
		BySupervisor: true,
	})
	if err == nil || err.Error() != "database unavailable" {
		t.Fatalf("err = %v, want database unavailable", err)
	}
}

func TestCreateTask_AgentInheritYOLO(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.AllowAllCommands = true

	created := model.Task{ID: 43, WorkspaceID: 1, CreatedBy: "agent", AllowAllCommands: true}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(43))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if !m.AllowAllCommands {
			return model.Task{}, fmt.Errorf("expected AllowAllCommands to be inherited from workspace")
		}
		return created, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Agent Task", CreatedBy: "agent", AllowAllCommands: false},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Task.AllowAllCommands {
		t.Errorf("expected task to have AllowAllCommands=true")
	}
}

func TestCreateTask_HumanOverrideYOLO(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.AllowAllCommands = true

	// Human explicitly sets AllowAllCommands to false
	created := model.Task{ID: 44, WorkspaceID: 1, CreatedBy: "human", AllowAllCommands: false}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(44))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if m.AllowAllCommands {
			return model.Task{}, fmt.Errorf("expected AllowAllCommands to stay false as requested by human")
		}
		return created, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Human Task", CreatedBy: "human", AllowAllCommands: false},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.AllowAllCommands {
		t.Errorf("expected task to have AllowAllCommands=false")
	}
}

// The workspace's notes are handed to the agent with the task, never stored
// in its body, where every read of the task repeated them.
func TestCreateTask_AgentTaskStoresTheBodyWithoutTheNotes(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.SelfLearningLoopNote = "Be concise."

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(45))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if m.Body != "Hello world." {
			return model.Task{}, fmt.Errorf("expected the body as given, got %q", m.Body)
		}
		return m, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{WorkspaceID: 1, Title: "Agent Task", Body: "Hello world.", Assignee: "agent"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Body != "Hello world." {
		t.Errorf("expected the body without the notes, got %q", resp.Task.Body)
	}
}

// A task created without a title, or with only spaces, is called Untitled:
// the interface names it afterwards with its local model.
func TestCreateTask_BlankTitleIsUntitled(t *testing.T) {
	for _, title := range []string{"", "   "} {
		t.Run("title "+strconv.Quote(title), func(t *testing.T) {
			e := newTestController(t)

			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.idgen.EXPECT().NextID().Return(int64(47))
			e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
				return m, nil
			})

			resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
				UserID: testUserIDStr,
				Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: title, Body: "Fix the login page", CreatedBy: "human"},
			})
			if err != nil {
				t.Fatalf("CreateTask returned %v, want the task created", err)
			}
			if resp.Task.Title != entity.UntitledTaskTitle {
				t.Errorf("CreateTask stored the title %q, want %q", resp.Task.Title, entity.UntitledTaskTitle)
			}
		})
	}
}

func TestCreateTask_ArchivedWorkspace(t *testing.T) {
	e := newTestController(t)

	archived := activeWorkspace()
	archivedAt := time.Now()
	archived.ArchivedAt = &archivedAt

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(archived, nil)

	_, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t"},
	})

	if err == nil {
		t.Fatal("expected error for archived workspace")
	}
	if !errors.Is(err, entity.ErrWorkspaceArchived) {
		t.Errorf("err = %v, want ErrWorkspaceArchived", err)
	}
}

func TestCreateTask_InvalidCronSchedule(t *testing.T) {
	e := newTestController(t)

	_, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", Status: "cron", CronSchedule: "not-a-cron"},
	})

	if err == nil {
		t.Fatal("expected error for invalid cron schedule")
	}
}

func TestCreateTask_ValidCronSchedule(t *testing.T) {
	e := newTestController(t)

	created := model.Task{ID: 5, WorkspaceID: 1, Title: "t", Status: "cron"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(5))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(created, nil)

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", Status: "cron", CronSchedule: "0 9 * * 1"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "cron" {
		t.Errorf("expected cron status, got %s", resp.Task.Status)
	}
}

func TestCreateTask_AllowsSubHourlyCronWithHumanAudience(t *testing.T) {
	e := newTestController(t)

	created := model.Task{ID: 6, WorkspaceID: 1, Title: "t", Status: "cron", CronSchedule: "*/15 * * * *"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(6))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if m.Status != "cron" {
			return model.Task{}, fmt.Errorf("expected cron status, got %s", m.Status)
		}
		return created, nil
	})
	ctx := context.WithValue(context.Background(), auth.CtxKeyMCPClaims, &auth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{auth.ActorHumanAudience},
		},
	})

	resp, err := e.controller.CreateTask(ctx, entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", CronSchedule: "*/15 * * * *"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.CronSchedule != "*/15 * * * *" {
		t.Errorf("expected sub-hourly cron schedule, got %s", resp.Task.CronSchedule)
	}
}

func TestCreateTask_RejectsSubHourlyCronWithoutHumanAudience(t *testing.T) {
	e := newTestController(t)

	_, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t", CronSchedule: "*/15 * * * *"},
	})
	if err == nil {
		t.Fatal("expected error for sub-hourly cron schedule without human audience")
	}
	if !strings.Contains(err.Error(), "granularity too fine") {
		t.Fatalf("expected granularity error, got %v", err)
	}
}

func TestCreateTask_RepositoryError(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.idgen.EXPECT().NextID().Return(int64(1))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).Return(model.Task{}, fmt.Errorf("database unavailable"))

	_, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "t"},
	})
	if err == nil {
		t.Fatal("expected error from repository")
	}
}

// ── GetTask ───────────────────────────────────────────────────────────────────

func TestGetTask_Success(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Title: "hello", Status: "ongoing"}
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return([]model.PanoDoc{{ID: 5, Title: "Plan"}}, nil)

	resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Title != "hello" {
		t.Errorf("expected title hello, got %s", resp.Task.Title)
	}
	if len(resp.PanoDocs) != 1 || resp.PanoDocs[0].ID != 5 || resp.PanoDocs[0].Title != "Plan" {
		t.Errorf("PanoDocs = %+v, want the task's doc 5, Plan", resp.PanoDocs)
	}
}

// The note the agent was last handed the task with comes with it; one that
// cannot be read leaves the task without one rather than failing the read.
func TestGetTask_AgentNote(t *testing.T) {
	for _, tc := range []struct {
		name    string
		readErr error
		want    *string
	}{
		{"read", nil, strPtr("Keep me posted.")},
		{"unreadable", errors.New("database unavailable"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, AgentNoteID: 77}, nil)
			e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
			e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)
			e.repo.EXPECT().GetAgentNote(gomock.Any(), int64(77)).Return(model.AgentNote{ID: 77, Text: "Keep me posted."}, tc.readErr)

			resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
			if err != nil {
				t.Fatalf("GetTask: %v", err)
			}
			if resp.Task.AgentNoteID != 77 {
				t.Errorf("AgentNoteID = %d, want 77", resp.Task.AgentNoteID)
			}
			if (resp.Task.AgentNote == nil) != (tc.want == nil) || (tc.want != nil && *resp.Task.AgentNote != *tc.want) {
				t.Errorf("AgentNote = %v, want %v", resp.Task.AgentNote, tc.want)
			}
		})
	}
}

func TestGetTask_PanoDocsError(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, errors.New("database unavailable"))

	if _, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err == nil {
		t.Fatal("GetTask succeeded, want the docs lookup's error")
	}
}

func TestGetTask_NotFound(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(99), testUserID).Return(model.Task{}, fmt.Errorf("not found"))

	_, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 99, UserID: testUserIDStr})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestGetTask_Full(t *testing.T) {
	e := newTestController(t)

	now := time.Now()
	task := model.Task{
		ID:          10,
		WorkspaceID: 1,
		Title:       "t",
		Body:        "b",
		Status:      "ongoing",
		CreatedAt:   now,
		UpdatedAt:   now,
		Attachments: []byte(`[{"id":"a1"}]`),
		Messages: []model.Message{
			{ID: 101, Text: "m1", Attachments: []byte(`[{"id":"a2"}]`)},
		},
		ToolCalls:     []model.ToolCall{{ID: 201, ToolName: "Bash"}},
		ToolCallCount: 250,
	}
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().ListTaskStateTransitions(gomock.Any(), int64(10)).Return(nil, nil)
	e.repo.EXPECT().ListPanoDocsOfTask(gomock.Any(), testUserID, int64(10), gomock.Any()).Return(nil, nil)

	resp, err := e.controller.GetTask(context.Background(), entity.GetTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Task.Attachments) != 1 || len(resp.Task.Messages) != 1 {
		t.Errorf("expected attachments and messages to be mapped")
	}
	if len(resp.Task.ToolCalls) != 1 || resp.Task.ToolCallCount != 250 {
		t.Errorf("tool calls = %+v of %d, want the latest one of 250", resp.Task.ToolCalls, resp.Task.ToolCallCount)
	}
}

// ── ListTasks ─────────────────────────────────────────────────────────────────

func TestListTasks_Success(t *testing.T) {
	e := newTestController(t)

	tasks := []model.Task{
		{ID: 1, Title: "a"},
		{ID: 2, Title: "b"},
	}
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return(tasks, nil)

	resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{WorkspaceID: 1, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Tasks) != 2 {
		t.Errorf("expected 2 tasks, got %d", len(resp.Tasks))
	}
}

func TestListTasks_Empty(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{}, nil)

	resp, err := e.controller.ListTasks(context.Background(), entity.ListTasksRequest{WorkspaceID: 1, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Tasks) != 0 {
		t.Errorf("expected 0 tasks")
	}
}

// ── RespondToTask ─────────────────────────────────────────────────────────────

func TestRespondToTask_Allow(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{task}, nil)
	e.idgen.EXPECT().NextID().Return(int64(100)) // attachment ID (always server-generated)
	e.idgen.EXPECT().NextID().Return(int64(101)) // message ID
	e.storage.EXPECT().Save(gomock.Any(), "data1").Return(nil)
	e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)

	resp, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1, TaskID: 10, Action: "allow", UserID: testUserIDStr,
		Attachments: []entity.Attachment{{ID: "att1", Data: "data1"}},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "ongoing" {
		t.Errorf("expected status ongoing, got %s", resp.Task.Status)
	}
}

func TestRespondToTask_AllowAll(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{task}, nil)
	e.idgen.EXPECT().NextID().Return(int64(100))
	e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)

	resp, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1, TaskID: 10, Action: "allow_all", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "ongoing" {
		t.Errorf("expected status ongoing")
	}
}

func TestRespondToTask_Reject(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "rejected"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.idgen.EXPECT().NextID().Return(int64(100))
	e.repo.EXPECT().DecideTask(gomock.Any(), gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)

	resp, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1, TaskID: 10, Action: "reject", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "rejected" {
		t.Errorf("expected status rejected, got %s", resp.Task.Status)
	}
}

// ── UpdateTaskStatus ──────────────────────────────────────────────────────────

func TestUpdateTaskStatus_Success(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "completed"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status").Return(updated, nil)

	resp, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "completed", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "completed" {
		t.Errorf("expected status completed, got %s", resp.Task.Status)
	}
}

// Push and email notify on ActionTaskUpdate alone, so a completion must raise
// it too, or a completion would notify nobody.
func TestUpdateTaskStatus_CompletionRaisesUpdate(t *testing.T) {
	ctrl := gomock.NewController(t)
	repo := mock_repo.NewMockRepository(ctrl)
	psSvc := mock_pubsub.NewMockService(ctrl)
	var actions []entity.Action
	psSvc.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
		actions = append(actions, req.Event.(entity.CRUDEvent).Action)
		return &pubsub.PublishResponse{}, nil
	}).AnyTimes()
	c := New(Params{Repository: repo, PubSub: psSvc})

	repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, nil)
	repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status").Return(model.Task{ID: 10, WorkspaceID: 1, Status: "completed"}, nil)

	if _, err := c.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "completed", UserID: testUserIDStr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []entity.Action{entity.ActionTaskUpdate, entity.ActionTaskComplete}
	if !slices.Equal(actions, want) {
		t.Errorf("published %v, want %v", actions, want)
	}
}

func TestUpdateTaskStatus_CronRejected(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "cron"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "ongoing", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrTaskScheduled) {
		t.Fatalf("expected ErrTaskScheduled, got %v", err)
	}
}

func TestUpdateTaskStatus_UnknownStatusRejected(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, nil)

	_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "done", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrInvalidTaskStatus) || err.Error() != "invalid task status: done. Use ongoing, blocked, completed, rejected or notstarted" {
		t.Fatalf("got %v", err)
	}
}

// A status in capitals is the status it names, held to the same rule of one
// ongoing task.
func TestUpdateTaskStatus_AnyCase(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}, nil)
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{{ID: 11, WorkspaceID: 1, Status: "ongoing"}}, nil)
	e.repo.EXPECT().CountTasks(gomock.Any(), gomock.Any(), testUserID).Return(int64(1), nil)

	_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "OnGoing", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateTaskStatus_OngoingConflict(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	ongoing := model.Task{ID: 11, WorkspaceID: 1, Status: "ongoing"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().ListTasks(gomock.Any(), gomock.Any(), testUserID).Return([]model.Task{ongoing}, nil)
	e.repo.EXPECT().CountTasks(gomock.Any(), gomock.Any(), testUserID).Return(int64(1), nil)

	_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "ongoing", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrAnotherTaskOngoing) {
		t.Fatalf("expected ErrAnotherTaskOngoing, got %v", err)
	}
}

func TestUpdateTaskStatus_ToBlocked(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "blocked"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status").Return(updated, nil)
	// Default pubsub expectation is already in newTestController

	resp, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "blocked", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "blocked" {
		t.Errorf("expected status 'blocked', got %s", resp.Task.Status)
	}
}

func TestUpdateTaskStatus_InvalidStatus(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateTaskStatus(context.Background(), entity.UpdateTaskStatusRequest{
		WorkspaceID: 1, TaskID: 10, Status: "bad_status", UserID: testUserIDStr,
	})
	if err == nil || !strings.Contains(err.Error(), "invalid task status") {
		t.Fatalf("expected invalid status error, got %v", err)
	}
}

func TestUpdateTaskOrder_Success(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, SortOrder: 1.0}
	updated := model.Task{ID: 10, WorkspaceID: 1, SortOrder: 2.5}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "SortOrder").Return(updated, nil)

	resp, err := e.controller.UpdateTaskOrder(context.Background(), entity.UpdateTaskOrderRequest{
		WorkspaceID: 1, TaskID: 10, SortOrder: 2.5, UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.SortOrder != 2.5 {
		t.Errorf("expected sort order 2.5, got %f", resp.Task.SortOrder)
	}
}

// ── UpdateTaskAllowAllCommands ────────────────────────────────────────────────

func TestUpdateTaskAllowAllCommands(t *testing.T) {
	errDB := errors.New("database unavailable")
	req := entity.UpdateTaskAllowAllCommandsRequest{WorkspaceID: 1, TaskID: 10, AllowAllCommands: true, UserID: testUserIDStr}

	t.Run("saves the row with the new setting", func(t *testing.T) {
		e := newTestController(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
		e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "AllowAllCommands", "GivenBackAt").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			return m, nil
		})
		resp, err := e.controller.UpdateTaskAllowAllCommands(context.Background(), req)
		if err != nil || !resp.Task.AllowAllCommands {
			t.Fatalf("got %+v, %v", resp, err)
		}
	})

	cases := []struct {
		name   string
		expect func(e *testEnv)
	}{
		{"the workspace cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDB)
		}},
		{"the task cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDB)
		}},
		{"the task cannot be saved", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "AllowAllCommands", "GivenBackAt").Return(model.Task{}, errDB)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			tc.expect(e)
			if _, err := e.controller.UpdateTaskAllowAllCommands(context.Background(), req); !errors.Is(err, errDB) {
				t.Fatalf("got %v, want the database error", err)
			}
		})
	}
}

// ── UpdateTaskBody ────────────────────────────────────────────────────────────

// A supervisor replaces a not started task's body, and nothing else of it; a
// started task keeps its body.
func TestUpdateTaskBody(t *testing.T) {
	errDB := errors.New("database unavailable")
	req := entity.UpdateTaskBodyRequest{WorkspaceID: 1, TaskID: 10, Body: "new", UserID: testUserIDStr}
	row := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Title: "Release", Body: "old", Status: "notstarted"}

	t.Run("saves the body alone", func(t *testing.T) {
		e := newTestController(t)
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(row, nil)
		e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Body").DoAndReturn(func(_ context.Context, m model.Task, _ ...string) (model.Task, error) {
			return m, nil
		})
		resp, err := e.controller.UpdateTaskBody(context.Background(), req)
		if err != nil || resp.Task.Body != "new" || resp.Task.Title != "Release" || resp.Task.Status != "notstarted" {
			t.Fatalf("got %+v, %v", resp, err)
		}
	})

	t.Run("a started task keeps its body", func(t *testing.T) {
		e := newTestController(t)
		started := row
		started.Status = "ongoing"
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(started, nil)
		_, err := e.controller.UpdateTaskBody(context.Background(), req)
		if !errors.Is(err, entity.ErrTaskStarted) || err.Error() != "only a not started task's body can be changed; this one is ongoing" {
			t.Fatalf("got %v", err)
		}
	})

	cases := []struct {
		name   string
		expect func(e *testEnv)
	}{
		{"the workspace cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDB)
		}},
		{"the task cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDB)
		}},
		{"the task cannot be saved", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(row, nil)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Body").Return(model.Task{}, errDB)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			tc.expect(e)
			if _, err := e.controller.UpdateTaskBody(context.Background(), req); !errors.Is(err, errDB) {
				t.Fatalf("got %v, want the database error", err)
			}
		})
	}
}

// ── UpdateTaskAssignee ────────────────────────────────────────────────────────

// Handing a task to the agent changes only its assignee: the notes go with
// the task when the agent is handed it, not into its body.
func TestUpdateTaskAssignee_ToTheAgentLeavesTheBodyAlone(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.SelfLearningLoopNote = "Be concise."

	task := model.Task{ID: 10, WorkspaceID: 1, Assignee: "human", Body: "Original body."}

	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Assignee", "GivenBackAt").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
		return m, nil
	})

	resp, err := e.controller.UpdateTaskAssignee(context.Background(), entity.UpdateTaskAssigneeRequest{
		WorkspaceID: 1, TaskID: 10, Assignee: "agent", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Assignee != "agent" {
		t.Errorf("expected assignee agent, got %s", resp.Task.Assignee)
	}
	if resp.Task.Body != "Original body." {
		t.Errorf("expected the body unchanged, got %q", resp.Task.Body)
	}
}

// Handing a task back leaves the body alone, so it names only the assignee: a
// body edited since this copy was read must not be written back over.
func TestUpdateTaskAssignee_ToHumanWritesOnlyTheAssignee(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Assignee: "agent", Body: "Original body."}
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Assignee").Return(model.Task{ID: 10, WorkspaceID: 1, Assignee: "human"}, nil)

	if _, err := e.controller.UpdateTaskAssignee(context.Background(), entity.UpdateTaskAssigneeRequest{
		WorkspaceID: 1, TaskID: 10, Assignee: "human", UserID: testUserIDStr,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Giving a task back is noted with the assignee, and turning allow-all on, which
// answers whatever waits, takes the note away. Nothing else touches it.
func TestATaskGivenBackIsNoted(t *testing.T) {
	e := newForkTaskEnv(t)
	ctx, ctrl, repo := e.ctx, e.c, e.c.repository
	task, err := repo.CreateTask(ctx, model.Task{ID: 10, WorkspaceID: fkParent, UserID: testUserID, Assignee: "agent", Status: "ongoing"})
	if err != nil {
		t.Fatal(err)
	}
	assign := func(to string) error {
		_, err := ctrl.UpdateTaskAssignee(ctx, entity.UpdateTaskAssigneeRequest{WorkspaceID: fkParent, TaskID: task.ID, Assignee: to, UserID: testUserIDStr})
		return err
	}
	allowAll := func(on bool) error {
		_, err := ctrl.UpdateTaskAllowAllCommands(ctx, entity.UpdateTaskAllowAllCommandsRequest{WorkspaceID: fkParent, TaskID: task.ID, AllowAllCommands: on, UserID: testUserIDStr})
		return err
	}
	edit := func(to string) error {
		row, err := repo.GetTaskRow(ctx, fkParent, task.ID, testUserID)
		if err == nil {
			row.Status = "notstarted"
			_, err = repo.UpdateTask(ctx, row, "Status")
		}
		if err != nil {
			return err
		}
		_, err = ctrl.UpdateScheduledTask(ctx, entity.UpdateScheduledTaskRequest{WorkspaceID: fkParent, TaskID: task.ID, Title: "t", Assignee: to, AllowAllCommands: true, UserID: testUserIDStr})
		return err
	}
	for _, step := range []struct {
		name  string
		do    func() error
		noted bool
	}{
		{"assigned to its own agent", func() error { return assign("agent") }, false},
		{"taken over", func() error { return assign("human") }, false},
		{"given back", func() error { return assign("agent") }, true},
		{"allow-all off", func() error { return allowAll(false) }, true},
		{"allow-all on", func() error { return allowAll(true) }, false},
		{"edited as the agent's", func() error { return edit("agent") }, false},
		{"taken over in an edit", func() error { return edit("human") }, false},
		{"given back in an edit", func() error { return edit("agent") }, true},
	} {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		row, err := repo.GetTaskRow(ctx, fkParent, task.ID, testUserID)
		if err != nil || (row.GivenBackAt != nil) != step.noted {
			t.Errorf("%s: given back at %v (%v), want noted %v", step.name, row.GivenBackAt, err, step.noted)
		}
	}
}

// ── UpdateTaskTitle ───────────────────────────────────────────────────────────

func TestUpdateTaskTitle_RenamesATaskInAnyStatusWithinSevenDays(t *testing.T) {
	e := newMachineTelemetryEnv(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Title: "Untitled", Status: "completed", CreatedAt: time.Now().Add(-6 * 24 * time.Hour)}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Title").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
		return m, nil
	})

	resp, err := e.controller.UpdateTaskTitle(context.Background(), entity.UpdateTaskTitleRequest{
		WorkspaceID: 1, TaskID: 10, Title: "  Fix the login page  ", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("UpdateTaskTitle returned %v, want the task renamed", err)
	}
	if resp.Task.Title != "Fix the login page" {
		t.Errorf("UpdateTaskTitle stored the title %q, want %q with the spaces trimmed", resp.Task.Title, "Fix the login page")
	}
	if resp.Task.Status != "completed" {
		t.Errorf("UpdateTaskTitle changed the status to %q, want it left completed", resp.Task.Status)
	}
	// Its own action, not task_update, which would email "status updated".
	if ev := e.only(t); ev.Action != entity.ActionTaskTitleUpdate || ev.ResourceID != 10 || ev.Actor != entity.ActorHuman {
		t.Errorf("UpdateTaskTitle published %+v, want a task_title_update on task 10 by a human", ev)
	}
}

func TestUpdateTaskTitle_RefusesATaskOlderThanSevenDays(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Title: "Old", CreatedAt: time.Now().Add(-8 * 24 * time.Hour)}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateTaskTitle(context.Background(), entity.UpdateTaskTitleRequest{
		WorkspaceID: 1, TaskID: 10, Title: "New", UserID: testUserIDStr,
	})
	if !errors.Is(err, entity.ErrTaskTitleLocked) {
		t.Fatalf("UpdateTaskTitle returned %v, want ErrTaskTitleLocked", err)
	}
}

func TestUpdateTaskTitle_RefusesABlankTitle(t *testing.T) {
	e := newTestController(t)

	_, err := e.controller.UpdateTaskTitle(context.Background(), entity.UpdateTaskTitleRequest{
		WorkspaceID: 1, TaskID: 10, Title: "  ", UserID: testUserIDStr,
	})
	if err == nil || err.Error() != "title is required" {
		t.Fatalf("UpdateTaskTitle returned %v, want \"title is required\"", err)
	}
}

func TestUpdateTaskTitle_PassesOnRepositoryFailures(t *testing.T) {
	errDB := errors.New("database unavailable")
	recent := model.Task{ID: 10, WorkspaceID: 1, CreatedAt: time.Now()}

	cases := []struct {
		name   string
		expect func(e *testEnv)
	}{
		{"the workspace cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, errDB)
		}},
		{"the task cannot be read", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, errDB)
		}},
		{"the task cannot be saved", func(e *testEnv) {
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(recent, nil)
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Title").Return(model.Task{}, errDB)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			tc.expect(e)
			_, err := e.controller.UpdateTaskTitle(context.Background(), entity.UpdateTaskTitleRequest{
				WorkspaceID: 1, TaskID: 10, Title: "New", UserID: testUserIDStr,
			})
			if !errors.Is(err, errDB) {
				t.Fatalf("UpdateTaskTitle returned %v, want the database error", err)
			}
		})
	}
}

// ── MoveTask ──────────────────────────────────────────────────────────────────

func TestMoveTask_Success(t *testing.T) {
	e := newTestController(t)

	source := activeWorkspace()
	dest := model.Workspace{ID: 2, UserID: testUserID, Name: "dest"}
	task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID, Title: "t"}
	updated := model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID, Title: "t"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(source, nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(dest, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	at := time.Now().UTC()
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{ID: 10, TurnStartedAt: &at}, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
		if m.WorkspaceID != 2 {
			return model.Task{}, fmt.Errorf("expected task to be reassigned to workspace 2, got %d", m.WorkspaceID)
		}
		return updated, nil
	})
	e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.LeftTurn == nil || !resp.LeftTurn.StartedAt.Equal(at) {
		t.Errorf("left %+v, want the turn that was running", resp.LeftTurn)
	}
	if resp.Task.WorkspaceID != 2 {
		t.Errorf("expected task moved to workspace 2, got %d", resp.Task.WorkspaceID)
	}
	// The tool calls are re-scoped in the database; the answer carries the row only.
	if len(resp.Task.ToolCalls) != 0 {
		t.Errorf("expected the row only, got tool calls %+v", resp.Task.ToolCalls)
	}
}

// The requests a move cancelled are announced, so that their agent is told and
// open pages drop their buttons.
func TestMoveTask_AnnouncesTheRequestsItCancelled(t *testing.T) {
	e := newTestController(t)
	events := publishedBy(t, e)

	task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID}
	updated := model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID, ClosedCards: []int64{100, 101}}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID").Return(updated, nil)
	e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)

	if _, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	}); err != nil {
		t.Fatal(err)
	}
	var cards []int64
	for _, ev := range *events {
		if ev.Action == entity.ActionMessageUpdate {
			cards = append(cards, ev.ResourceID)
		}
	}
	if !slices.Equal(cards, []int64{100, 101}) {
		t.Errorf("announced cards %v", cards)
	}
}

// TestMoveTask_UpdateToolCallsWorkspaceIDError ensures a failure reconciling
// ToolCall.WorkspaceID (denormalized from the task) surfaces as an error
// instead of silently leaving tool-call rows pointing at the old workspace.
func TestMoveTask_UpdateToolCallsWorkspaceIDError(t *testing.T) {
	e := newTestController(t)
	events := publishedBy(t, e)

	task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID}
	updated := model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID, ClosedCards: []int64{100}}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID").Return(updated, nil)
	e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(fmt.Errorf("database unavailable"))

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error when reconciling tool-call workspace fails, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
	// The move is made: what it cancelled is still announced.
	if !slices.ContainsFunc(*events, func(ev entity.CRUDEvent) bool { return ev.Action == entity.ActionMessageUpdate && ev.ResourceID == 100 }) {
		t.Errorf("the cancelled card was not announced: %v", *events)
	}
}

// TestMoveTask_UpdateSlackTaskThreadWorkspaceIDError ensures a failure
// reconciling SlackTaskThread.WorkspaceID (denormalized from the task, and
// used to route inbound Slack replies) surfaces as an error instead of
// silently stranding the thread on the task's old workspace.
func TestMoveTask_UpdateSlackTaskThreadWorkspaceIDError(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID}
	updated := model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID").Return(updated, nil)
	e.repo.EXPECT().UpdateToolCallsWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(nil)
	e.repo.EXPECT().UpdateSlackTaskThreadWorkspaceID(gomock.Any(), int64(10), int64(2)).Return(fmt.Errorf("database unavailable"))

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error when reconciling slack thread workspace fails, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

// TestMoveTask_DestinationNotOwned ensures a task cannot be moved into a
// workspace the caller does not own, even though the source workspace check
// passes (IDOR).
func TestMoveTask_DestinationNotOwned(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{}, base.ErrNotFound)

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error due to unowned destination workspace, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

// TestMoveTask_SourceNotOwned ensures a task in a workspace the caller does
// not own cannot be moved out of it (IDOR).
func TestMoveTask_SourceNotOwned(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(model.Workspace{}, base.ErrNotFound)

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error due to unowned source workspace, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestMoveTask_TaskNotFound(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error when task is not found, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestMoveTask_UpdateTaskError(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, UserID: testUserID}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(2), testUserID).Return(model.Workspace{ID: 2, UserID: testUserID}, nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().GetTaskAgentSession(gomock.Any(), int64(10), int64(1), testUserID).Return(model.TaskAgentSession{}, base.ErrNotFound)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "WorkspaceID").Return(model.Task{}, fmt.Errorf("database unavailable"))

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 2, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error when update fails, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

func TestMoveTask_SameWorkspace(t *testing.T) {
	e := newTestController(t)

	resp, err := e.controller.MoveTask(context.Background(), entity.MoveTaskRequest{
		WorkspaceID: 1, TaskID: 10, DestinationWorkspaceID: 1, UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatalf("expected error when moving task to its current workspace, got nil")
	}
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
}

// ── ReplyToTask ───────────────────────────────────────────────────────────────

func TestReplyToTask_Success(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.idgen.EXPECT().NextID().Return(int64(101))
	e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), base.ResumeIfBlocked).Return(task, nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	resp, err := e.controller.ReplyToTask(context.Background(), entity.ReplyToTaskRequest{
		WorkspaceID: 1, TaskID: 10, Text: "hello", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.ID != 10 {
		t.Errorf("unexpected task ID %d", resp.Task.ID)
	}
	if resp.MessageID != 101 {
		t.Errorf("message id = %d, want 101, the message the reply posted", resp.MessageID)
	}
}

// A message, by reply or by a text response, puts a blocked, completed or
// rejected task back to ongoing; a notstarted, ongoing or schedule task keeps
// its status, which is not written. Only a completed one is reported reopened.
// A task assigned to the human keeps any status: it changes only by hand.
// A text response with nothing in it posts no message and changes nothing.
func TestMessage_ResumesTheTask(t *testing.T) {
	// Each says whether the message reopened the task, and sets whether it
	// resumed it.
	resumed := false
	send := map[string]func(c Controller, text string) (bool, error){
		"reply": func(c Controller, text string) (bool, error) {
			rs, err := c.ReplyToTask(context.Background(), entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 10, Text: text, UserID: testUserIDStr})
			if err != nil {
				return false, err
			}
			resumed = rs.Resumed
			return rs.Reopened, nil
		},
		"respond": func(c Controller, text string) (bool, error) {
			rs, err := c.RespondToTask(context.Background(), entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: "text", Text: text, UserID: testUserIDStr})
			if err != nil {
				return false, err
			}
			resumed = rs.Resumed
			return rs.Reopened, nil
		},
	}
	expect := func(t *testing.T, e *testEnv, withMessage bool, assignee, from, want string) {
		task := model.Task{ID: 10, WorkspaceID: 1, Status: from, Assignee: assignee}
		e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
		e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
		update := func(_ context.Context, m model.Task, columns ...string) (model.Task, error) {
			if m.Status != want {
				t.Errorf("status = %q, want %q", m.Status, want)
			}
			if writes := slices.Contains(columns, "Status"); writes != (from != want) {
				t.Errorf("columns = %v, want Status written only when it changes", columns)
			}
			return m, nil
		}
		if withMessage {
			e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, msg model.Message, m model.Task, columns ...string) (model.Task, error) {
				if waits := assignee == "agent" && from != "notstarted" && from != "cron"; msg.WaitsForAgent != waits {
					t.Errorf("waits for the agent: %v, want %v", msg.WaitsForAgent, waits)
				}
				return update(ctx, m, columns...)
			})
		} else {
			e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(update)
		}
		e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	}
	for path, sendFn := range send {
		for _, assignee := range []string{"agent", "human"} {
			for from, want := range map[string]string{
				"blocked":    "ongoing",
				"completed":  "ongoing",
				"rejected":   "ongoing",
				"notstarted": "notstarted",
				"ongoing":    "ongoing",
				"cron":       "cron",
			} {
				byAgent := assignee == "agent"
				if !byAgent {
					want = from
				}
				t.Run(path+"/"+assignee+"/"+from, func(t *testing.T) {
					e := newTestController(t)
					expect(t, e, path == "respond", assignee, from, want)
					e.idgen.EXPECT().NextID().Return(int64(101))
					if path == "reply" {
						e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, msg model.Message) error {
							if waits := byAgent && from != "notstarted" && from != "cron"; msg.WaitsForAgent != waits {
								t.Errorf("waits for the agent: %v, want %v", msg.WaitsForAgent, waits)
							}
							return nil
						})
					}
					reopened, err := sendFn(e.controller, "hello")
					if err != nil {
						t.Fatalf("%s: %v", path, err)
					}
					if reopened != (byAgent && from == "completed") {
						t.Errorf("reopened = %v, want it only for the agent's completed task", reopened)
					}
					if resumed != (from != want) {
						t.Errorf("resumed = %v, want it only for a task put back to ongoing", resumed)
					}
				})
			}
		}
	}
	t.Run("respond/empty", func(t *testing.T) {
		e := newTestController(t)
		expect(t, e, false, "agent", "completed", "completed")
		reopened, err := send["respond"](e.controller, "")
		if err != nil {
			t.Fatalf("respond: %v", err)
		}
		if reopened {
			t.Error("reopened = true, want false: nothing was posted")
		}
	})
}

// ── UpdateScheduledTask ───────────────────────────────────────────────────────

func TestUpdateScheduledTask_Success(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", CronSchedule: "0 8 * * 1"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", Title: "new title", CronSchedule: "0 9 * * 1"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status", "CronSchedule", "CronDueAt", "Title", "Body", "Assignee", "AllowAllCommands", "ClearContext", "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID").Return(updated, nil)

	resp, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "new title", CronSchedule: "0 9 * * 1", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Title != "new title" {
		t.Errorf("expected 'new title', got %s", resp.Task.Title)
	}
}

func TestUpdateScheduledTask_NotStartedToCron(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "notstarted"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", Title: "scheduled title", CronSchedule: "0 9 * * 1"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status", "CronSchedule", "CronDueAt", "Title", "Body", "Assignee", "AllowAllCommands", "ClearContext", "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
		if m.Status != "cron" {
			t.Errorf("expected status 'cron', got %s", m.Status)
		}
		return updated, nil
	})

	resp, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "scheduled title", CronSchedule: "0 9 * * 1", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.Status != "cron" {
		t.Errorf("expected status 'cron', got %s", resp.Task.Status)
	}
}

func TestUpdateScheduledTask_NonCronTask_Rejected(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, CronSchedule: "0 9 * * 1", UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for non-cron task")
	}
}

func TestUpdateScheduledTask_InvalidCron(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "cron"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, CronSchedule: "bad cron", UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for invalid cron schedule")
	}
}

func TestUpdateScheduledTask_AllowsSubHourlyCronWithHumanAudience(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "cron"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "cron", CronSchedule: "*/15 * * * *"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any(), "Status", "CronSchedule", "CronDueAt", "Title", "Body", "Assignee", "AllowAllCommands", "ClearContext", "AgentID", "AgentModelID", "AgentEffortID", "AgentModeID").DoAndReturn(func(ctx context.Context, m model.Task, _ ...string) (model.Task, error) {
		if m.CronSchedule != "*/15 * * * *" {
			return model.Task{}, fmt.Errorf("expected sub-hourly cron schedule, got %s", m.CronSchedule)
		}
		return updated, nil
	})
	ctx := context.WithValue(context.Background(), auth.CtxKeyMCPClaims, &auth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Audience: jwt.ClaimStrings{auth.ActorHumanAudience},
		},
	})

	resp, err := e.controller.UpdateScheduledTask(ctx, entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "t", CronSchedule: "*/15 * * * *", UserID: testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.CronSchedule != "*/15 * * * *" {
		t.Errorf("expected sub-hourly cron schedule, got %s", resp.Task.CronSchedule)
	}
}

func TestUpdateScheduledTask_RejectsSubHourlyCronWithoutHumanAudience(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "cron"}
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)

	_, err := e.controller.UpdateScheduledTask(context.Background(), entity.UpdateScheduledTaskRequest{
		WorkspaceID: 1, TaskID: 10, Title: "t", CronSchedule: "*/15 * * * *", UserID: testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for sub-hourly cron schedule without human audience")
	}
	if !strings.Contains(err.Error(), "granularity too fine") {
		t.Fatalf("expected granularity error, got %v", err)
	}
}

func TestUpdateMessageMetadata_Success(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, nil)
	e.repo.EXPECT().UpdateMessageMetadata(gomock.Any(), int64(10), int64(500), gomock.Any()).Return(nil)

	err := e.controller.UpdateMessageMetadata(context.Background(), entity.UpdateMessageMetadataRequest{
		WorkspaceID: 1,
		TaskID:      10,
		MessageID:   500,
		Metadata:    map[string]string{"foo": "bar"},
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteTask_Success(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(10)).Return(nil, nil)
	e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), int64(10), testUserID).Return(
		[]model.TaskAttachment{{TaskID: 10, ID: "a1"}, {TaskID: 10, ID: "a2"}}, nil)
	expectNobodyNames(e.repo, 10)
	e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), gomock.Any()).Return(nil, nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(1, 10, "a1")).Return(nil)
	e.storage.EXPECT().Delete(storage.AttachmentKey(1, 10, "a2")).Return(nil)

	_, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// expectNobodyNames has nothing left name the files kept under the tasks
// owners.
func expectNobodyNames(repo *mock_repo.MockRepository, owners ...int64) {
	repo.EXPECT().ListTaskFiles(gomock.Any(), base.AnyAccount, owners).Return(nil, nil)
	repo.EXPECT().ListRunFiles(gomock.Any(), base.AnyAccount, owners).Return(nil, nil)
	repo.EXPECT().ListStrandedRunFiles(gomock.Any(), testUserID).Return(nil, nil)
}

// A schedule and its runs share the files kept flat from before each task had
// its own: deleting one leaves them while another task names them, and the
// last takes them. Nothing goes when that cannot be read, and nothing more is
// read once every file is found named.
func TestDeleteTask_AScheduleSharedFlatFile(t *testing.T) {
	const task, schedule = int64(10), int64(9)
	type read struct {
		files []model.TaskAttachment
		err   error
	}
	named := func(taskID, parentID int64) read {
		return read{files: []model.TaskAttachment{{TaskID: taskID, ParentID: parentID, ID: "a1"}}}
	}
	other := read{files: []model.TaskAttachment{{TaskID: schedule, ID: "other"}}}
	down := read{err: errors.New("down")}
	for name, tc := range map[string]struct {
		parent int64
		owners []int64
		reads  []read // of the tasks, their runs, the stranded runs and the account
		kept   bool
	}{
		"a run of a schedule that names it": {parent: schedule, owners: []int64{schedule, task}, reads: []read{named(schedule, 0)}, kept: true},
		"a run beside another":              {parent: schedule, owners: []int64{schedule, task}, reads: []read{{}, named(11, schedule)}, kept: true},
		"a schedule with a run":             {owners: []int64{task}, reads: []read{{}, named(11, task)}, kept: true},
		"a schedule with a run of a run":    {owners: []int64{task}, reads: []read{{}, {}, named(12, 11)}, kept: true},
		// A run's own message file, which its schedule never named.
		"a run's own, the schedule staying": {parent: schedule, owners: []int64{schedule, task}, reads: []read{other, {}, {}, other}},
		"the last to name it":               {parent: schedule, owners: []int64{schedule, task}, reads: []read{{}, {}, {}, {}}},
		"an unrelated task names it":        {owners: []int64{task}, reads: []read{{}, {}, {}, named(50, 0)}, kept: true},
		"the account unread":                {owners: []int64{task}, reads: []read{{}, {}, {}, down}, kept: true},
		"the tasks unread":                  {owners: []int64{task}, reads: []read{down}, kept: true},
		"the runs unread":                   {owners: []int64{task}, reads: []read{{}, down}, kept: true},
		"the stranded runs unread":          {owners: []int64{task}, reads: []read{{}, {}, down}, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			flat, err := storage.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			nested, err := storage.NewNested(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := flat.Save("a1", "cG5n"); err != nil {
				t.Fatal(err)
			}
			e := newTestController(t)
			e.controller.(*controller).storage = storage.WithFlatOwners(nested, flat, func(string) int64 {
				return monoflake.IDFromBase62(testUserIDStr).Int64()
			})
			e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
			e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, task).Return(nil, nil)
			e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), task, testUserID).Return(
				[]model.TaskAttachment{{TaskID: task, ParentID: tc.parent, ID: "a1"}}, nil)
			for i, r := range tc.reads {
				switch i {
				case 0:
					e.repo.EXPECT().ListTaskFiles(gomock.Any(), base.AnyAccount, tc.owners).Return(r.files, r.err)
				case 1:
					e.repo.EXPECT().ListRunFiles(gomock.Any(), base.AnyAccount, tc.owners).Return(r.files, r.err)
				case 2:
					e.repo.EXPECT().ListStrandedRunFiles(gomock.Any(), testUserID).Return(r.files, r.err)
				case 3:
					e.repo.EXPECT().ListAccountFiles(gomock.Any(), testUserID).Return(r.files, r.err)
				}
			}
			if !tc.kept {
				e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), gomock.Any()).Return(nil, nil)
			}

			if _, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: task, UserID: testUserIDStr}); err != nil {
				t.Fatal(err)
			}
			if _, err := flat.LoadRaw("a1"); (err == nil) != tc.kept {
				t.Errorf("the flat file kept: %v, want %v", err == nil, tc.kept)
			}
		})
	}
}

// Whose a flat file is, is asked once: a read that failed says nobody's, and
// the file stays though a second would say it is the account's.
func TestDeleteTask_AFlatFilesOwnerUnreadOnce(t *testing.T) {
	flat, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nested, err := storage.NewNested(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := flat.Save("a1", "cG5n"); err != nil {
		t.Fatal(err)
	}
	asked := 0
	e := newTestController(t)
	e.controller.(*controller).storage = storage.WithFlatOwners(nested, flat, func(string) int64 {
		if asked++; asked == 1 {
			return 0
		}
		return testUserID
	})
	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().ListPanoDocIDsOfTask(gomock.Any(), testUserID, int64(10)).Return(nil, nil)
	e.repo.EXPECT().DeleteTask(gomock.Any(), int64(1), int64(10), testUserID).Return([]model.TaskAttachment{{TaskID: 10, ID: "a1"}}, nil)
	expectNobodyNames(e.repo, 10)
	e.repo.EXPECT().ListWorkspaceIDResets(gomock.Any(), gomock.Any()).Return(nil, nil)
	if _, err := e.controller.DeleteTask(context.Background(), entity.DeleteTaskRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}); err != nil {
		t.Fatal(err)
	}
	if _, err := flat.LoadRaw("a1"); err != nil {
		t.Errorf("the file nobody checked the account for is gone: %v", err)
	}
}

// A message whose write failed may have been stored all the same, when the
// failure came as the database committed: its file goes only once its task is
// known to be gone.
func TestAFailedMessagesFile(t *testing.T) {
	lost := errors.New("connection lost while committing")
	atts := func() []entity.Attachment {
		return []entity.Attachment{{Filename: "a.txt", MimeType: "text/plain", Data: "aGk="}}
	}
	for name, tc := range map[string]struct {
		check error
		gone  bool
	}{
		"the task is there": {},
		"unknown":           {check: errors.New("down")},
		"the task is gone":  {check: base.ErrNotFound, gone: true},
	} {
		for _, respond := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/respond=%v", name, respond), func(t *testing.T) {
				e := newTestController(t)
				e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil).AnyTimes()
				e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}, nil).AnyTimes()
				e.idgen.EXPECT().NextID().Return(int64(77)).AnyTimes()
				e.storage.EXPECT().Save(storage.AttachmentKey(1, 10, monoflake.ID(77).String()), "aGk=").Return(nil)
				e.repo.EXPECT().CheckTaskOwner(gomock.Any(), int64(10), testUserID).Return(tc.check)
				if tc.gone {
					e.storage.EXPECT().Delete(storage.AttachmentKey(1, 10, monoflake.ID(77).String())).Return(nil)
				}
				var err error
				if respond {
					e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(model.Task{}, lost)
					_, err = e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{WorkspaceID: 1, TaskID: 10, Action: "text", Text: "hi", Attachments: atts(), UserID: testUserIDStr})
				} else {
					e.repo.EXPECT().CreateMessage(gomock.Any(), gomock.Any()).Return(lost)
					_, err = e.controller.ReplyToTask(context.Background(), entity.ReplyToTaskRequest{WorkspaceID: 1, TaskID: 10, Text: "hi", Attachments: atts(), UserID: testUserIDStr})
				}
				if !errors.Is(err, lost) {
					t.Errorf("err = %v", err)
				}
			})
		}
	}
}

func TestGetAttachment_Success(t *testing.T) {
	e := newTestController(t)

	attsJSON, _ := json.Marshal([]entity.Attachment{{ID: "att-1", Filename: "f.txt", MimeType: "text/plain"}})
	task := model.Task{ID: 10, WorkspaceID: 1, Attachments: datatypes.JSON(attsJSON)}

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	expectOwnWorkspace(e, 1)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "att-1")).Return([]byte("content"), nil)

	resp, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{
		WorkspaceID:  1,
		TaskID:       10,
		AttachmentID: "att-1",
		UserID:       testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(resp.Data) != "content" {
		t.Errorf("expected content, got %q", string(resp.Data))
	}
	if resp.Filename != "f.txt" || resp.MimeType != "text/plain" {
		t.Errorf("unexpected metadata: %s %s", resp.Filename, resp.MimeType)
	}
}

// A card keeps naming a workspace that was merged into another.
func TestGetAttachment_OfAMergedWorkspace(t *testing.T) {
	get := func(e *testEnv) error {
		_, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{WorkspaceID: 1, TaskID: 10, AttachmentID: "a", UserID: testUserIDStr, LinkOnly: true})
		return err
	}
	e := newTestController(t)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound).Times(2)
	e.repo.EXPECT().MergedInto(gomock.Any(), int64(1), testUserID).Return(int64(2), nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(2), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 2, UserID: testUserID, Attachments: datatypes.JSON(`[{"id":"a","url":"https://l/a"}]`)}, nil)
	if err := get(e); err != nil {
		t.Errorf("err = %v", err)
	}
	e.repo.EXPECT().MergedInto(gomock.Any(), int64(1), testUserID).Return(int64(0), base.ErrNotFound)
	if err := get(e); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("of one that was not: %v", err)
	}
}

func TestGetAttachment_SuccessMessageAttachment(t *testing.T) {
	e := newTestController(t)

	msgAttsJSON, _ := json.Marshal([]entity.Attachment{{ID: "att-msg", Filename: "photo.png", MimeType: "image/png"}})
	task := model.Task{
		ID:          10,
		WorkspaceID: 1,
		Messages:    []model.Message{{ID: 99, TaskID: 10, Attachments: datatypes.JSON(msgAttsJSON)}},
	}

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	expectOwnWorkspace(e, 1)
	e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "att-msg")).Return([]byte("imgdata"), nil)

	resp, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{
		WorkspaceID:  1,
		TaskID:       10,
		AttachmentID: "att-msg",
		UserID:       testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Filename != "photo.png" || resp.MimeType != "image/png" {
		t.Errorf("unexpected metadata: %s %s", resp.Filename, resp.MimeType)
	}
}

func TestGetAttachment_TaskNotFound(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)
	e.repo.EXPECT().MergedInto(gomock.Any(), int64(1), testUserID).Return(int64(0), base.ErrNotFound)

	_, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{
		WorkspaceID:  1,
		TaskID:       10,
		AttachmentID: "att-1",
		UserID:       testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for task not found / access denied")
	}
}

func TestGetAttachment_AttachmentNotFound(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10, WorkspaceID: 1}, nil)

	_, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{
		WorkspaceID:  1,
		TaskID:       10,
		AttachmentID: "att-missing",
		UserID:       testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error for attachment not in task")
	}
}

// Only a file that is not there is not found, which the app says is gone for
// good. A store that fails for a moment is an error of its own.
func TestGetAttachment_FileNotFound(t *testing.T) {
	down := errors.New("the store timed out")
	for name, tc := range map[string]struct{ read, want error }{
		"no file":                    {fs.ErrNotExist, base.ErrNotFound},
		"a bucket that will not say": {s3.ErrAccessDenied, s3.ErrAccessDenied},
		"a failed read":              {down, down},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTestController(t)
			attsJSON, _ := json.Marshal([]entity.Attachment{{ID: "att-1", Filename: "f.txt", MimeType: "text/plain"}})
			task := model.Task{ID: 10, WorkspaceID: 1, Attachments: datatypes.JSON(attsJSON)}

			e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
			expectOwnWorkspace(e, 1)
			e.storage.EXPECT().LoadRaw(storage.AttachmentKey(1, 10, "att-1")).Return(nil, tc.read)

			_, err := e.controller.GetAttachment(context.Background(), entity.GetAttachmentRequest{
				WorkspaceID:  1,
				TaskID:       10,
				AttachmentID: "att-1",
				UserID:       testUserIDStr,
			})
			wantErrIs(t, "GetAttachment", err, tc.want)
		})
	}
}

func TestRespondToTask_AttachmentOnly(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	e.idgen.EXPECT().NextID().Return(int64(200)) // attachment ID
	e.idgen.EXPECT().NextID().Return(int64(201)) // message ID
	e.storage.EXPECT().Save(gomock.Any(), "base64data").Return(nil)
	e.repo.EXPECT().PostMessage(gomock.Any(), gomock.Any(), gomock.Any(), base.ResumeIfBlocked).DoAndReturn(
		func(_ context.Context, m model.Message, _ model.Task, _ ...string) (model.Task, error) {
			if len(m.Attachments) == 0 {
				return model.Task{}, fmt.Errorf("expected attachments to be stored in message")
			}
			return updated, nil
		},
	)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)

	_, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1,
		TaskID:      10,
		Action:      "text",
		Text:        "", // no text — attachment only
		Attachments: []entity.Attachment{{Data: "base64data", Filename: "img.png", MimeType: "image/png"}},
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRespondToTask_EmptyTextAndNoAttachments(t *testing.T) {
	e := newTestController(t)

	task := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}
	updated := model.Task{ID: 10, WorkspaceID: 1, Status: "ongoing"}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(activeWorkspace(), nil)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(task, nil)
	// No PostMessage expected — empty text + no attachments should not create a message
	e.repo.EXPECT().UpdateTask(gomock.Any(), gomock.Any()).Return(updated, nil)
	e.repo.EXPECT().GetTask(gomock.Any(), int64(1), int64(10), testUserID).Return(updated, nil)

	_, err := e.controller.RespondToTask(context.Background(), entity.RespondToTaskRequest{
		WorkspaceID: 1,
		TaskID:      10,
		Action:      "text",
		Text:        "",
		Attachments: nil,
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// ── GetWorkspaceTaskCounts ───────────────────────────────────────────────────

func TestGetWorkspaceTaskCounts_Success(t *testing.T) {
	e := newTestController(t)

	expectedCounts := map[string]int64{
		"ongoing":    2,
		"notstarted": 3,
		"scheduled":  1,
		"completed":  5,
		"pending":    0,
	}

	e.repo.EXPECT().GetWorkspaceTaskCountsByCategory(gomock.Any(), int64(1), testUserID).Return(expectedCounts, nil)

	resp, err := e.controller.GetWorkspaceTaskCounts(context.Background(), entity.GetWorkspaceTaskCountsRequest{
		WorkspaceID: 1,
		UserID:      testUserIDStr,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if resp["ongoing"] != 2 || resp["notstarted"] != 3 || resp["completed"] != 5 {
		t.Errorf("unexpected counts returned: %v", resp)
	}
}

func TestGetWorkspaceTaskCounts_WithForks(t *testing.T) {
	e := newTestController(t)
	e.repo.EXPECT().GetTaskCountsWithForks(gomock.Any(), int64(1), testUserID).Return(map[string]int64{"ongoing": 4}, nil)
	counts, err := e.controller.GetWorkspaceTaskCounts(context.Background(), entity.GetWorkspaceTaskCountsRequest{WorkspaceID: 1, WithForks: true, UserID: testUserIDStr})
	if err != nil || counts["ongoing"] != 4 {
		t.Errorf("counts = %v, %v", counts, err)
	}
	if !taskFilterOf(entity.ListTasksRequest{WorkspaceID: 1, WithForks: true}).WithForks {
		t.Error("a list with forks is asked for without them")
	}
}

func TestGetWorkspaceTaskCounts_Error(t *testing.T) {
	e := newTestController(t)

	e.repo.EXPECT().GetWorkspaceTaskCountsByCategory(gomock.Any(), int64(1), testUserID).Return(nil, fmt.Errorf("database unavailable"))

	_, err := e.controller.GetWorkspaceTaskCounts(context.Background(), entity.GetWorkspaceTaskCountsRequest{
		WorkspaceID: 1,
		UserID:      testUserIDStr,
	})
	if err == nil {
		t.Fatal("expected error from repository call")
	}
}

// An agent that says nothing about clearing gets what the workspace prefers.
func TestCreateTask_AgentInheritsClearContextDefault(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.ClearContextDefault = true

	created := model.Task{ID: 61, WorkspaceID: 1, CreatedBy: "agent", ClearContext: true}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(61))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if !m.ClearContext {
			return model.Task{}, fmt.Errorf("expected ClearContext to be inherited from workspace")
		}
		return created, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Agent Task", CreatedBy: "agent"},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Task.ClearContext {
		t.Errorf("expected task to have ClearContext=true")
	}
}

// A human turning the icon off in a workspace that defaults it on means off.
// The form always sends the toggle's real state, so this is the common case
// rather than a corner: without it the setting would be a floor, not a default.
func TestCreateTask_HumanOverridesClearContextDefault(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()
	ws.ClearContextDefault = true

	created := model.Task{ID: 62, WorkspaceID: 1, CreatedBy: "human", ClearContext: false}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(62))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if m.ClearContext {
			return model.Task{}, fmt.Errorf("expected ClearContext to stay false as requested by human")
		}
		return created, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Human Task", CreatedBy: "human", ClearContext: false},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Task.ClearContext {
		t.Errorf("expected task to have ClearContext=false")
	}
}

// A task that asks for it in a workspace that does not default it on.
func TestCreateTask_ClearContextAskedForExplicitly(t *testing.T) {
	e := newTestController(t)

	ws := activeWorkspace()

	created := model.Task{ID: 63, WorkspaceID: 1, CreatedBy: "human", ClearContext: true}

	e.repo.EXPECT().GetWorkspace(gomock.Any(), int64(1), testUserID).Return(ws, nil)
	e.idgen.EXPECT().NextID().Return(int64(63))
	e.repo.EXPECT().CreateTask(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, m model.Task) (model.Task, error) {
		if !m.ClearContext {
			return model.Task{}, fmt.Errorf("expected ClearContext to be carried through as asked")
		}
		return created, nil
	})

	resp, err := e.controller.CreateTask(context.Background(), entity.CreateTaskRequest{
		UserID: testUserIDStr,
		Task:   entity.Task{Assignee: "agent", WorkspaceID: 1, Title: "Human Task", CreatedBy: "human", ClearContext: true},
	})

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Task.ClearContext {
		t.Errorf("expected task to have ClearContext=true")
	}
}

// ── ListTaskToolCalls ─────────────────────────────────────────────────────────

func TestListTaskToolCalls_Pages(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limit     int
		wantLimit int
	}{
		{"the default page", 0, base.TaskToolCallsPage},
		{"a smaller page", 20, 20},
		{"capped", 5000, maxToolCallsPage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestController(t)
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
			e.repo.EXPECT().ListToolCalls(gomock.Any(), int64(10), int64(77), tc.wantLimit).Return([]model.ToolCall{{ID: 5, TaskID: 10, ToolName: "Bash", Status: "allowed"}}, nil)

			resp, err := e.controller.ListTaskToolCalls(context.Background(), entity.ListTaskToolCallsRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr, Before: 77, Limit: tc.limit})
			if err != nil {
				t.Fatal(err)
			}
			if want := (entity.ToolCall{ID: 5, TaskID: 10, ToolName: "Bash", Status: "allowed"}); len(resp.ToolCalls) != 1 || resp.ToolCalls[0] != want {
				t.Errorf("tool calls = %+v", resp.ToolCalls)
			}
		})
	}
}

func TestListTaskToolCalls_Failures(t *testing.T) {
	req := entity.ListTaskToolCallsRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}

	e := newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)
	if _, err := e.controller.ListTaskToolCalls(context.Background(), req); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a task elsewhere: %v, want ErrNotFound", err)
	}

	e = newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
	e.repo.EXPECT().ListToolCalls(gomock.Any(), int64(10), int64(0), base.TaskToolCallsPage).Return(nil, fmt.Errorf("db down"))
	if _, err := e.controller.ListTaskToolCalls(context.Background(), req); err == nil {
		t.Error("a failed read returned no error")
	}
}

// ── GetTaskPlan ───────────────────────────────────────────────────────────────

func TestGetTaskPlan(t *testing.T) {
	at := time.Date(2026, 10, 18, 0, 0, 0, 0, time.UTC)
	e := newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
	e.repo.EXPECT().GetTaskPlan(gomock.Any(), int64(10)).Return(model.TaskPlan{ID: 10, Content: "- [ ] Read", Version: 2, CreatedAt: at, UpdatedAt: at}, nil)

	resp, err := e.controller.GetTaskPlan(context.Background(), entity.GetTaskPlanRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil {
		t.Fatal(err)
	}
	if want := (entity.TaskPlan{ID: 10, Content: "- [ ] Read", Version: 2, CreatedAt: at, UpdatedAt: at}); resp.Plan == nil || *resp.Plan != want {
		t.Errorf("plan = %+v, want %+v", resp.Plan, want)
	}

	e = newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
	e.repo.EXPECT().GetTaskPlan(gomock.Any(), int64(10)).Return(model.TaskPlan{}, base.ErrNotFound)
	resp, err = e.controller.GetTaskPlan(context.Background(), entity.GetTaskPlanRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr})
	if err != nil || resp.Plan != nil {
		t.Errorf("a task with no plan: plan = %+v, err = %v; want nil, nil", resp.Plan, err)
	}
}

func TestGetTaskPlan_Failures(t *testing.T) {
	req := entity.GetTaskPlanRequest{WorkspaceID: 1, TaskID: 10, UserID: testUserIDStr}

	e := newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{}, base.ErrNotFound)
	if _, err := e.controller.GetTaskPlan(context.Background(), req); !errors.Is(err, base.ErrNotFound) {
		t.Errorf("a task elsewhere: %v, want ErrNotFound", err)
	}

	e = newTestController(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(1), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
	e.repo.EXPECT().GetTaskPlan(gomock.Any(), int64(10)).Return(model.TaskPlan{}, errors.New("db down"))
	if _, err := e.controller.GetTaskPlan(context.Background(), req); err == nil {
		t.Errorf("a database error returned nil")
	}
}
