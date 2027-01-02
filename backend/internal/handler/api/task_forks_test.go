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
	"slices"
	"strings"
	"sync"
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

func (m resumedCrud) SendHeldMessage(_ context.Context, req entity.SendHeldMessageRequest) (*entity.SendHeldMessageResponse, error) {
	return &entity.SendHeldMessageResponse{Task: m.task(req.TaskID), Resumed: m.resumed}, nil
}

func (m resumedCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return true, nil
}

// taskForks takes each task it is asked about to workspace to, or none for 0.
type taskForks struct {
	to       int64
	arriving int
	// resumed is what each Take was told, and with how many still arriving.
	resumed []bool
	waited  []int
}

func (f *taskForks) Arriving(int64) func() {
	f.arriving++
	return sync.OnceFunc(func() { f.arriving-- })
}

func (f *taskForks) Take(_ context.Context, _ string, t entity.Task, resumed bool) (entity.Task, bool) {
	f.resumed, f.waited = append(f.resumed, resumed), append(f.waited, f.arriving)
	if f.to != 0 {
		t.WorkspaceID = f.to
	}
	return t, f.to != 0
}

// However a person writes in a task, its message is offered to a fork first. One
// taken is pushed to nobody here, and answered where its task now is. One that
// resumed nothing is no longer arriving as it asks, or two would wait for each
// other.
func TestAResumedTaskIsOfferedAFork(t *testing.T) {
	for name, send := range map[string]struct {
		handler func(*handler) fiber.Handler
		body    string
	}{
		"reply":   {(*handler).replyToTask, `{"reply":{"text":"hi"}}`},
		"respond": {(*handler).respondToTask, `{"response":{"action":"text","text":"hi"}}`},
		"a2ui":    {(*handler).sendA2uiAction, `{"messageId":"` + monoflake.ID(5).String() + `","surfaceId":"s","sourceComponentId":"ok","name":"approve"}`},
		"held":    {(*handler).sendHeldMessage, ""},
	} {
		for _, tc := range []struct {
			name               string
			resumed            bool
			to, pushed, answer int64
		}{
			{"taken", true, 2, 0, 2},
			{"queued", true, 1, 0, 1},
			{"not taken", true, 0, 1, 1},
			{"taken with another", false, 2, 0, 2},
			{"not resumed", false, 0, 1, 1},
		} {
			t.Run(name+" "+tc.name, func(t *testing.T) {
				srv, forks := &fakeWorkspaceServer{}, &taskForks{to: tc.to}
				h := &handler{crud: resumedCrud{resumed: tc.resumed}, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New(), taskForks: forks}
				app := fiber.New()
				app.Post("/workspaces/:id/tasks/:taskID/messages/:messageID", func(c fiber.Ctx) error {
					signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
					return send.handler(h)(c)
				})
				req := httptest.NewRequest(http.MethodPost, "/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(48).String()+"/messages/"+monoflake.ID(5).String(), strings.NewReader(send.body))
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
				waited := 0
				if tc.resumed {
					waited = 1
				}
				if !slices.Equal(forks.resumed, []bool{tc.resumed}) || !slices.Equal(forks.waited, []int{waited}) || forks.arriving != 0 {
					t.Errorf("asked %v with %v arriving, %d left", forks.resumed, forks.waited, forks.arriving)
				}
				if pushed := len(srv.calls) + srv.handOvers; int64(pushed) != tc.pushed {
					t.Errorf("pushed %v, %d hand-overs; want %d", srv.calls, srv.handOvers, tc.pushed)
				}
			})
		}
	}
}
