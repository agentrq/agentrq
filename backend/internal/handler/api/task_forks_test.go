// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// resumedCrud answers each way a person writes in a task.
type resumedCrud struct {
	crud.Controller
	resumed bool
}

func (m resumedCrud) task(id int64) entity.Task {
	return entity.Task{ID: id, WorkspaceID: 1, Assignee: "agent", Status: "ongoing"}
}

func (m resumedCrud) ReplyToTask(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	return &entity.ReplyToTaskResponse{Task: m.task(req.TaskID), Resumed: m.resumed}, nil
}

func (m resumedCrud) RespondToTask(_ context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	return &entity.RespondToTaskResponse{Task: m.task(req.TaskID), Resumed: m.resumed}, nil
}

func (m resumedCrud) SendA2uiAction(_ context.Context, req entity.SendA2uiActionRequest) (*entity.SendA2uiActionResponse, error) {
	return &entity.SendA2uiActionResponse{Task: m.task(req.TaskID), Resumed: m.resumed}, nil
}

// taskForks takes each task it is asked about to workspace 2, or none.
type taskForks struct {
	takes bool
	asked int
}

func (f *taskForks) Take(_ context.Context, _ string, t entity.Task) (entity.Task, bool) {
	f.asked++
	if f.takes {
		t.WorkspaceID = 2
	}
	return t, f.takes
}

// However a person writes in a task, one a message resumed is offered a fork
// first. One taken is pushed to nobody here, and answered where it now is.
func TestAResumedTaskIsOfferedAFork(t *testing.T) {
	for name, send := range map[string]struct {
		handler func(*handler) fiber.Handler
		body    string
	}{
		"reply":   {(*handler).replyToTask, `{"reply":{"text":"hi"}}`},
		"respond": {(*handler).respondToTask, `{"response":{"action":"text","text":"hi"}}`},
		"a2ui":    {(*handler).sendA2uiAction, `{"messageId":"` + monoflake.ID(5).String() + `","surfaceId":"s","sourceComponentId":"ok","name":"approve"}`},
	} {
		for _, tc := range []struct {
			name                  string
			resumed, takes        bool
			asked, pushed, answer int64
		}{
			{"taken", true, true, 1, 0, 2},
			{"not taken", true, false, 1, 1, 1},
			{"not resumed", false, true, 0, 1, 1},
		} {
			t.Run(name+" "+tc.name, func(t *testing.T) {
				srv, forks := &fakeWorkspaceServer{}, &taskForks{takes: tc.takes}
				h := &handler{crud: resumedCrud{resumed: tc.resumed}, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New(), taskForks: forks}
				app := fiber.New()
				app.Post("/workspaces/:id/tasks/:taskID", func(c fiber.Ctx) error {
					signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
					return send.handler(h)(c)
				})
				req := httptest.NewRequest(http.MethodPost, "/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(48).String(), strings.NewReader(send.body))
				req.Header.Set("Content-Type", "application/json")
				res, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(res.Body)
				var got struct {
					Task struct {
						WorkspaceID string `json:"workspaceId"`
					} `json:"task"`
				}
				if err := json.Unmarshal(b, &got); err != nil || res.StatusCode != http.StatusOK || got.Task.WorkspaceID != monoflake.ID(tc.answer).String() {
					t.Errorf("answered %d %s, want the task in workspace %d", res.StatusCode, b, tc.answer)
				}
				if int64(forks.asked) != tc.asked || int64(len(srv.calls)) != tc.pushed {
					t.Errorf("asked %d, pushed %v; want %d and %d", forks.asked, srv.calls, tc.asked, tc.pushed)
				}
			})
		}
	}
}
