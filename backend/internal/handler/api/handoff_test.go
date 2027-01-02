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
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/internal/service/taskinstruction"
)

// mockCrudHandOff answers HandOffTask and the handler's room check.
type mockCrudHandOff struct {
	crud.Controller
	asked   entity.HandOffTaskRequest
	left    *agentlink.CutTurn
	err     error
	ongoing []entity.Task
}

func (m *mockCrudHandOff) HandOffTask(_ context.Context, req entity.HandOffTaskRequest) (*entity.HandOffTaskResponse, error) {
	m.asked = req
	if m.err != nil {
		return nil, m.err
	}
	return &entity.HandOffTaskResponse{LeftTurn: m.left, Task: entity.Task{ID: req.TaskID, WorkspaceID: req.WorkspaceID, Assignee: "agent",
		Status: "notstarted", Body: "Review the poller", ChosenAgent: req.Agent}}, nil
}

func (m *mockCrudHandOff) ListTasks(context.Context, entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	return &entity.ListTasksResponse{Tasks: m.ongoing}, nil
}

// handOff posts body to task 48's handoff through a handler over c and mgr,
// and answers the status and body.
func handOff(t *testing.T, c *mockCrudHandOff, mgr mcpManager, body string) (int, string) {
	t.Helper()
	h := &handler{crud: c, mcpManager: mgr, bus: eventbus.New()}
	app := fiber.New()
	app.Post("/api/v1"+_routePathHandOff, func(ctx fiber.Ctx) error {
		signedin.Set(ctx, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.handOffTask()(ctx)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(48).String()+"/handoff", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// A handoff stops the turn the old agent is on and offers the task to the
// new agent at once, as a new task, when it has room.
func TestHandOffTask_StopsTheOldTurnAndOffersTheTask(t *testing.T) {
	srv := &fakeWorkspaceServer{room: true}
	c := &mockCrudHandOff{}
	status, body := handOff(t, c, &fakeMCPManager{server: srv}, `{"agent":"codex-acp","model":"gpt-5","effort":"high","text":"Pick it up from the fork path"}`)

	if status != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", status, body)
	}
	if want := (entity.HandOffTaskRequest{WorkspaceID: 1, TaskID: 48, UserID: monoflake.ID(100).String(), Agent: "codex-acp", Model: "gpt-5", Effort: "high", Text: "Pick it up from the fork path"}); c.asked != want {
		t.Errorf("asked %+v, want %+v", c.asked, want)
	}
	if !slices.Equal(srv.cancelled, []int64{48}) {
		t.Errorf("stopped %v, want task 48", srv.cancelled)
	}
	if len(srv.stopped) != 0 {
		t.Error("the hand-off counted as the person's own Stop, which drops what waits for the agent")
	}
	if !slices.Equal(srv.released, []int64{48}) {
		t.Errorf("released %v, want task 48: the old agent's session is to be forgotten", srv.released)
	}
	if srv.notifiedTaskID != 48 || !strings.Contains(srv.notifiedContent, "[Task "+monoflake.ID(48).String()+"]") {
		t.Errorf("pushed task %d with %q, want task 48 handed over as a new task", srv.notifiedTaskID, srv.notifiedContent)
	}
	var got struct {
		Task struct {
			Status      string `json:"status"`
			ChosenAgent string `json:"chosenAgent"`
		} `json:"task"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || got.Task.Status != "notstarted" || got.Task.ChosenAgent != "codex-acp" {
		t.Errorf("answered %s, want the task, not started, for codex-acp", body)
	}
}

// What was written with the hand-off is in the first push, before the body and
// with its files: the new agent would otherwise start on the old work.
func TestHandOffTask_TheFirstPushCarriesTheNote(t *testing.T) {
	srv := &fakeWorkspaceServer{room: true, brief: "Only the error path is left."}
	handOff(t, &mockCrudHandOff{}, &fakeMCPManager{server: srv}, `{"agent":"codex-acp","text":"Only the error path is left."}`)

	id := monoflake.ID(48).String()
	if want := "[Task " + id + "]" + taskinstruction.Start(id) + "\nOnly the error path is left.\nDetails:\nReview the poller"; srv.notifiedContent != want {
		t.Errorf("pushed %q, want %q", srv.notifiedContent, want)
	}
	if !slices.Equal(srv.notifiedMessages, []int64{9}) || len(srv.notifiedAttachments) != 1 || srv.notifiedAttachments[0].ID != "note-file" {
		t.Errorf("pushed as messages %v with files %v, want the note's own", srv.notifiedMessages, srv.notifiedAttachments)
	}
	// As the poller words it, or a native agent takes its offer for a second task.
	if want := "\nOnly the error path is left.Review the poller"; !srv.notifiedOffer || srv.notifiedBrief != want {
		t.Errorf("offered as %q, want %q", srv.notifiedBrief, want)
	}
}

// A new agent with no room is offered the task by the poller later; with no
// server running nothing is stopped or offered.
func TestHandOffTask_NoRoomNoPush(t *testing.T) {
	busy := &fakeWorkspaceServer{room: false}
	handOff(t, &mockCrudHandOff{ongoing: []entity.Task{{ID: 49, Status: "ongoing"}}}, &fakeMCPManager{server: busy}, `{"agent":"codex-acp"}`)
	if !slices.Equal(busy.cancelled, []int64{48}) || len(busy.calls) != 0 {
		t.Errorf("stopped %v and sent %v, want task 48 stopped and nothing pushed", busy.cancelled, busy.calls)
	}

	none := &fakeWorkspaceServer{room: true}
	if status, _ := handOff(t, &mockCrudHandOff{}, noServerManager{&fakeMCPManager{server: none}}, `{"agent":"codex-acp"}`); status != http.StatusOK {
		t.Fatalf("status = %d, want 200 with no server", status)
	}
	if len(none.cancelled) != 0 || len(none.calls) != 0 {
		t.Errorf("stopped %v and sent %v with no server, want neither", none.cancelled, none.calls)
	}
}

// A task named by no valid id is refused before anything is asked.
func TestHandOffTask_BadTaskID(t *testing.T) {
	c := &mockCrudHandOff{}
	h := &handler{crud: c, mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{}}, bus: eventbus.New()}
	app := fiber.New()
	app.Post("/api/v1"+_routePathHandOff, func(ctx fiber.Ctx) error {
		signedin.Set(ctx, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.handOffTask()(ctx)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/-/handoff", strings.NewReader(`{"agent":"codex-acp"}`))
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusUnprocessableEntity || c.asked.TaskID != 0 {
		t.Errorf("status = %d, asked %+v; want 422 and nothing asked", res.StatusCode, c.asked)
	}
}

// A refused handoff says why, and touches no agent.
func TestHandOffTask_Refused(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		body string
		want int
	}{
		{"same agent", &entity.HandOffError{Message: "the task is already codex-acp's", Conflict: true}, `{"agent":"codex-acp"}`, http.StatusConflict},
		{"human's task", &entity.HandOffError{Message: "the task is assigned to the human: assign it to the agent first"}, `{"agent":"codex-acp"}`, http.StatusUnprocessableEntity},
		{"not JSON", nil, `{`, http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := &fakeWorkspaceServer{room: true}
			status, body := handOff(t, &mockCrudHandOff{err: tc.err}, &fakeMCPManager{server: srv}, tc.body)
			if status != tc.want {
				t.Fatalf("status = %d (%s), want %d", status, body, tc.want)
			}
			if tc.err != nil && !strings.Contains(body, tc.err.Error()) {
				t.Errorf("body %s does not say %q", body, tc.err.Error())
			}
			if len(srv.cancelled) != 0 || len(srv.calls) != 0 {
				t.Errorf("stopped %v and sent %v for a refused handoff", srv.cancelled, srv.calls)
			}
		})
	}
}

// What a turn between two connections left open is closed as its task goes to
// another agent or workspace, unless an agent is on it still.
func TestLeftTurnIsClosed(t *testing.T) {
	left := &agentlink.CutTurn{TaskID: 2}
	for name, c := range map[string]struct {
		runs bool
		turn *agentlink.CutTurn
		want int
	}{"moving": {false, left, 1}, "still run here": {true, left, 0}, "none": {false, nil, 0}} {
		srv := &fakeWorkspaceServer{runs: c.runs}
		handOff(t, &mockCrudHandOff{left: c.turn}, &fakeMCPManager{server: srv}, `{"agent":"codex-acp"}`)
		if len(srv.closed) != c.want {
			t.Errorf("%s, handed over: closed %+v, want %d", name, srv.closed, c.want)
		}
		srv = &fakeWorkspaceServer{runs: c.runs}
		app := errPathTaskApp(&handler{crud: &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 3}, left: c.turn}, bus: eventbus.New(), mcpManager: &fakeMCPManager{server: srv}})
		errPathDo(t, app, http.MethodPatch, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/workspace", `{"workspace":{"value":"`+errPathOther+`"}}`)
		if len(srv.closed) != c.want {
			t.Errorf("%s, moved: closed %+v, want %d", name, srv.closed, c.want)
		}
	}
}

// restartedCrud answers a move of an ongoing task whose old agent runs on.
type restartedCrud struct {
	errPathCrud
	ongoing []entity.Task
}

func (m *restartedCrud) MoveTask(context.Context, entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	return &entity.MoveTaskResponse{Restarted: true, TurnGoesOn: true, Task: entity.Task{ID: 48, WorkspaceID: monoflake.IDFromBase62(errPathOther).Int64(),
		Assignee: "agent", Status: "notstarted", Body: "Review the poller"}}, nil
}

func (m *restartedCrud) ListTasks(context.Context, entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	return &entity.ListTasksResponse{Tasks: m.ongoing}, nil
}

// A moved task that was ongoing is offered to its new agent at once, when that
// has room, and the answer says that the old one could not be stopped.
func TestMoveTask_OffersARestartedTask(t *testing.T) {
	for name, c := range map[string]struct {
		room    bool
		ongoing []entity.Task
		offered bool
	}{
		"idle": {offered: true},
		"busy": {ongoing: []entity.Task{{ID: 49, Status: "ongoing"}}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := &fakeWorkspaceServer{room: c.room}
			app := errPathTaskApp(&handler{crud: &restartedCrud{ongoing: c.ongoing}, bus: eventbus.New(), mcpManager: &fakeMCPManager{server: srv}})
			status, body := errPathDo(t, app, http.MethodPatch, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/workspace", `{"workspace":{"value":"`+errPathOther+`"}}`)
			if status.StatusCode != http.StatusOK || !strings.Contains(body, `"turnGoesOn":true`) {
				t.Fatalf("answered %d %s", status.StatusCode, body)
			}
			if got := srv.notifiedTaskID == 48; got != c.offered {
				t.Errorf("offered %v, want %v", got, c.offered)
			}
		})
	}
}
