// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type mockCrudBlockers struct {
	crud.Controller
	got entity.UpdateBlockerTaskIDsRequest
	err error
}

func (m *mockCrudBlockers) UpdateBlockerTaskIDs(_ context.Context, rq entity.UpdateBlockerTaskIDsRequest) (*entity.UpdateBlockerTaskIDsResponse, error) {
	m.got = rq
	n := 1
	return &entity.UpdateBlockerTaskIDsResponse{Task: entity.Task{ID: rq.TaskID, WorkspaceID: rq.WorkspaceID, WaitingOn: &n},
		BlockedBy: []entity.TaskBlocker{{TaskID: 5, WorkspaceID: 2, Title: "secret", Status: "ongoing"}}}, m.err
}

func TestUpdateBlockerTaskIDsRoute(t *testing.T) {
	user := monoflake.ID(100).String()
	for _, tc := range []struct {
		name, body string
		err        error
		status     int
	}{
		{"changed", `{"addTaskIds":["00000000005"],"removeTaskIds":["00000000006"]}`, nil, http.StatusOK},
		{"unreadable", `{"addTaskIds":["-"]}`, nil, http.StatusUnprocessableEntity},
		{"refused", `{"addTaskIds":["00000000005"]}`, &entity.TaskBlockerError{Message: "no", Conflict: true}, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus, ctrl := eventbus.New(), &mockCrudBlockers{err: tc.err}
			events := bus.Subscribe(1, user, user)
			h := &handler{crud: ctrl, bus: bus}
			app := fiber.New()
			app.Patch("/workspaces/:id/tasks/:taskID/blockers", func(c fiber.Ctx) error {
				signedin.Set(c, user, user)
				return h.updateBlockerTaskIDs()(c)
			})
			resp, err := app.Test(httptest.NewRequest(http.MethodPatch, "/workspaces/00000000001/tasks/00000000009/blockers", strings.NewReader(tc.body)))
			if err != nil || resp.StatusCode != tc.status {
				t.Fatalf("answered %+v, %v; want %d", resp, err, tc.status)
			}
			body, _ := io.ReadAll(resp.Body)
			var live string
			select {
			case b := <-events:
				live = string(b)
			default:
			}
			if tc.status != http.StatusOK {
				if live != "" {
					t.Errorf("a refused change told the pages %s", live)
				}
				return
			}
			if rq := ctrl.got; rq.WorkspaceID != 1 || rq.TaskID != 9 || rq.UserID != user || !slices.Equal(rq.AddTaskIDs, []int64{5}) || !slices.Equal(rq.RemoveTaskIDs, []int64{6}) {
				t.Errorf("asked for %+v", rq)
			}
			if !strings.Contains(string(body), `"title":"secret"`) || !strings.Contains(live, `"waitingOn":1`) || strings.Contains(live, "secret") {
				t.Errorf("answered %s and told the pages %s; want the title in the answer alone", body, live)
			}
		})
	}
}

// A task that waits on another is not pushed as it is made; one that waits on
// nothing more is.
func TestATaskThatWaitsIsNotOffered(t *testing.T) {
	for waits, pushed := range map[int]int64{0: 48, 1: 0} {
		srv := &fakeWorkspaceServer{}
		h := &handler{mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New(), crud: &mockCrudCreateTask{
			listTasksFunc: func(context.Context, entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
				return &entity.ListTasksResponse{}, nil
			},
		}}
		h.OfferTask(t.Context(), monoflake.ID(100).String(), entity.Task{ID: 48, WorkspaceID: 1, Assignee: "agent", Status: "notstarted", ClearContext: true, WaitingOn: &waits})
		if srv.notifiedTaskID != pushed || pushed == 0 && len(srv.calls) != 0 {
			t.Errorf("waiting on %d: pushed %d after %v, want %d", waits, srv.notifiedTaskID, srv.calls, pushed)
		}
	}
}
