// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// noServerManager is a manager with no server running for the workspace.
type noServerManager struct{ *fakeMCPManager }

func (noServerManager) Get(int64, string) workspaceServer { return nil }

// createWhileBusy creates a human's task for the agent while task 49 is
// ongoing, through the given manager.
func createWhileBusy(t *testing.T, mgr mcpManager) {
	t.Helper()
	created := entity.Task{ID: 48, WorkspaceID: 1, CreatedBy: "human", Assignee: "agent", Status: "notstarted", Title: "Created mid-work"}
	working := entity.Task{ID: 49, WorkspaceID: 1, Assignee: "agent", Status: "ongoing", Title: "In progress"}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			return &entity.ListTasksResponse{Tasks: []entity.Task{working, created}}, nil
		},
	}
	h := &handler{crud: crudCtrl, mcpManager: mgr, bus: eventbus.New()}
	app := fiber.New()
	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})
	body := `{"task":{"title":"Created mid-work","createdBy":"human","assignee":"agent"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
}

// Another task being ongoing leaves room for an agent it is not on: the
// server, which knows the agents, decides, and a free one gets the task.
func TestCreateTask_PushesToAFreeAgentBesideABusyOne(t *testing.T) {
	srv := &fakeWorkspaceServer{room: true}
	createWhileBusy(t, &fakeMCPManager{server: srv})

	if !slices.Equal(srv.roomAsked, []int64{48}) {
		t.Errorf("room was asked for %v, want the new task 48", srv.roomAsked)
	}
	if srv.notifiedTaskID != 48 {
		t.Errorf("notified task %d, want 48: a free agent was attached", srv.notifiedTaskID)
	}
}

// With no server running there is no agent to have room.
func TestCreateTask_NoServerNoRoomWhileBusy(t *testing.T) {
	srv := &fakeWorkspaceServer{room: true}
	createWhileBusy(t, noServerManager{&fakeMCPManager{server: srv}})

	if len(srv.calls) != 0 || len(srv.roomAsked) != 0 {
		t.Errorf("calls = %v, room asked %v; want neither with no server", srv.calls, srv.roomAsked)
	}
}

// A fork of the task one agent works on goes to another that is free, as
// ongoing, straight away.
func TestForkTask_GoesToAFreeAgentBesideTheBusyOne(t *testing.T) {
	ctrl := &mockCrudForkTask{ongoing: []entity.Task{{ID: 9, Status: "ongoing"}}}
	srv := &fakeWorkspaceServer{room: true}
	resp := postFork(t, ctrl, srv, `{"messageId":"`+monoflake.ID(5).String()+`"}`)

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d, want 201", resp.StatusCode)
	}
	if ctrl.got.Status != "ongoing" {
		t.Errorf("the fork was requested as %q, want ongoing", ctrl.got.Status)
	}
	if srv.notifiedTaskID != 77 {
		t.Errorf("notified task %d, want the fork 77", srv.notifiedTaskID)
	}
}
