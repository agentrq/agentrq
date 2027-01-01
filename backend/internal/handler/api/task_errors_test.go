// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// The error paths of the task routes: a request the mapper refuses, a
// controller that fails, and — where nothing else reaches it — the success
// that follows. Each route is driven through registerTaskRoutes, so a route
// wired to the wrong handler fails here too.

var (
	errPathUser      = monoflake.ID(100).String()
	errPathWorkspace = monoflake.ID(1).String()
	errPathTask      = monoflake.ID(2).String()
	errPathOther     = monoflake.ID(3).String()
	errPathDBDown    = errors.New("database is down")
)

// errPathCrud is a crud.Controller that answers every call the task routes
// make: with err when it is set, otherwise with task. Anything else panics
// through the nil embedded interface, which is the point.
type errPathCrud struct {
	left *agentlink.CutTurn
	crud.Controller
	err  error
	task entity.Task

	// access is CheckWorkspaceAccess's answer, accessErr its error.
	access    bool
	accessErr error

	// closed is CloseExpiredElicitation's answer; closeErr its error.
	closed   *entity.CloseExpiredElicitationResponse
	closeErr error

	attachment *entity.GetAttachmentResponse

	// reopened is what RespondToTask and ReplyToTask report.
	reopened bool
}

func (m *errPathCrud) CreateTask(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.CreateTaskResponse{Task: m.task}, nil
}

func (m *errPathCrud) ListTasks(context.Context, entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.ListTasksResponse{Tasks: []entity.Task{m.task}}, nil
}

func (m *errPathCrud) GetTask(context.Context, entity.GetTaskRequest) (*entity.GetTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.GetTaskResponse{Task: m.task}, nil
}

func (m *errPathCrud) RespondToTask(context.Context, entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.RespondToTaskResponse{Task: m.task, MessageID: 101, Reopened: m.reopened}, nil
}

func (m *errPathCrud) ReplyToTask(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.ReplyToTaskResponse{Task: m.task, MessageID: 101, Reopened: m.reopened}, nil
}

func (m *errPathCrud) UpdateTaskStatus(context.Context, entity.UpdateTaskStatusRequest) (*entity.UpdateTaskStatusResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateTaskStatusResponse{Task: m.task}, nil
}

func (m *errPathCrud) UpdateTaskOrder(context.Context, entity.UpdateTaskOrderRequest) (*entity.UpdateTaskOrderResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateTaskOrderResponse{Task: m.task}, nil
}

func (m *errPathCrud) UpdateTaskAssignee(context.Context, entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateTaskAssigneeResponse{Task: m.task}, nil
}

func (m *errPathCrud) MoveTask(context.Context, entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.MoveTaskResponse{Task: m.task, LeftTurn: m.left}, nil
}

func (m *errPathCrud) UpdateTaskAllowAllCommands(context.Context, entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateTaskAllowAllCommandsResponse{Task: m.task}, nil
}

func (m *errPathCrud) UpdateScheduledTask(context.Context, entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.UpdateScheduledTaskResponse{Task: m.task}, nil
}

func (m *errPathCrud) DeleteTask(context.Context, entity.DeleteTaskRequest) (*entity.DeleteTaskResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.DeleteTaskResponse{}, nil
}

func (m *errPathCrud) GetAttachment(context.Context, entity.GetAttachmentRequest) (*entity.GetAttachmentResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.attachment, nil
}

func (m *errPathCrud) GetGlobalTaskStats(context.Context, string) (*entity.GlobalTaskStatsResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &entity.GlobalTaskStatsResponse{PendingTasks: 4, ScheduledTasks: 2}, nil
}

func (m *errPathCrud) GetTaskOverview(context.Context, string) (*entity.GetTaskOverviewResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	at := time.Date(2026, 10, 31, 1, 0, 0, 0, time.UTC)
	return &entity.GetTaskOverviewResponse{Workspaces: []entity.WorkspaceTaskOverview{{
		WorkspaceID: 5,
		Counts:      map[string]int64{"ongoing": 1},
		Tasks:       []entity.TaskPreview{{ID: 7, WorkspaceID: 5, Title: "t", Status: "cron", Assignee: "agent", CronSchedule: "0 9 * * *", CreatedAt: at, UpdatedAt: at}},
	}}}, nil
}

func (m *errPathCrud) GetWorkspaceTaskCounts(context.Context, entity.GetWorkspaceTaskCountsRequest) (map[string]int64, error) {
	if m.err != nil {
		return nil, m.err
	}
	return map[string]int64{"ongoing": 1}, nil
}

func (m *errPathCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return m.access, m.accessErr
}

func (m *errPathCrud) CloseExpiredElicitation(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
	return m.closed, m.closeErr
}

// errPathTaskApp mounts the task routes behind a stand-in for the auth
// middleware, which only ever sets the caller.
func errPathTaskApp(h *handler) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		signedin.Set(c, errPathUser, errPathUser)
		return c.Next()
	})
	h.router = app
	if h.mcpManager == nil {
		h.mcpManager = &fakeMCPManager{} // no server, as in production when nothing is connected
	}
	if err := h.registerTaskRoutes(); err != nil {
		panic(err)
	}
	return app
}

func errPathDo(t *testing.T, app *fiber.App, method, path, body string) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := withSignInCookie(httptest.NewRequest(method, path, rd))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

// errPathEventType drains one event from a bus subscription, or "" if none
// was published.
func errPathEventType(t *testing.T, ch chan []byte) string {
	t.Helper()
	select {
	case line := <-ch:
		var evt struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(string(line), "data: "), "\n\n")), &evt); err != nil {
			t.Fatalf("unreadable event %q: %v", line, err)
		}
		return evt.Type
	default:
		return ""
	}
}

func TestTaskRoutes_RefuseWhatTheMapperCannotRead(t *testing.T) {
	// Nothing behind the controller: a refused request must never reach it.
	app := errPathTaskApp(&handler{crud: &errPathCrud{}})

	task := "/workspaces/" + errPathWorkspace + "/tasks/" + errPathTask
	bad := "/workspaces/!/tasks/" + errPathTask
	cases := []struct {
		name, method, path, body string
	}{
		{"create without a creator", http.MethodPost, "/workspaces/" + errPathWorkspace + "/tasks", `{"task":{"title":"t"}}`},
		{"get with a bad workspace", http.MethodGet, bad, ""},
		{"respond without an action", http.MethodPost, task + "/respond", `{"response":{}}`},
		{"reply that is not JSON", http.MethodPost, task + "/reply", `{`},
		{"status without a value", http.MethodPatch, task + "/status", `{"status":{}}`},
		{"order that is not JSON", http.MethodPatch, task + "/order", `{`},
		{"order with a bad workspace", http.MethodPatch, bad + "/order", `{"order":{"value":1}}`},
		{"assignee without a value", http.MethodPatch, task + "/assignee", `{"assignee":{}}`},
		{"move that is not JSON", http.MethodPatch, task + "/workspace", `{`},
		{"move to no workspace", http.MethodPatch, task + "/workspace", `{"workspace":{"value":""}}`},
		{"allow-all that is not JSON", http.MethodPatch, task + "/allow_all", `{`},
		{"allow-all with a bad workspace", http.MethodPatch, bad + "/allow_all", `{"allowAll":{"value":true}}`},
		{"schedule without a title", http.MethodPut, task + "/scheduled", `{"task":{}}`},
		{"delete with a bad workspace", http.MethodDelete, bad, ""},
		{"events for a bad workspace", http.MethodGet, "/workspaces/!/events", ""},
		{"attachment with a bad workspace", http.MethodGet, bad + "/attachments/att-1", ""},
		{"counts for a bad workspace", http.MethodGet, "/workspaces/!/tasks/counts", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := errPathDo(t, app, tc.method, tc.path, tc.body)
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (body %s)", resp.StatusCode, body)
			}
			if body != string(_invalidPayload) {
				t.Errorf("body = %s, want the invalid-payload error", body)
			}
		})
	}
}

func TestTaskRoutes_AnswerAControllerFailureWithItsStatus(t *testing.T) {
	task := "/workspaces/" + errPathWorkspace + "/tasks/" + errPathTask
	cases := []struct {
		name, method, path, body string
	}{
		{"create", http.MethodPost, "/workspaces/" + errPathWorkspace + "/tasks", `{"task":{"title":"t","createdBy":"human","assignee":"agent"}}`},
		{"list", http.MethodGet, "/tasks", ""},
		{"get", http.MethodGet, task, ""},
		{"respond", http.MethodPost, task + "/respond", `{"response":{"action":"allow"}}`},
		{"reply", http.MethodPost, task + "/reply", `{"reply":{"text":"hi"}}`},
		{"status", http.MethodPatch, task + "/status", `{"status":{"value":"completed"}}`},
		{"order", http.MethodPatch, task + "/order", `{"order":{"value":1.5}}`},
		{"assignee", http.MethodPatch, task + "/assignee", `{"assignee":{"value":"agent"}}`},
		{"move", http.MethodPatch, task + "/workspace", `{"workspace":{"value":"` + errPathOther + `"}}`},
		{"allow-all", http.MethodPatch, task + "/allow_all", `{"allowAll":{"value":true}}`},
		{"schedule", http.MethodPut, task + "/scheduled", `{"task":{"title":"t","cronSchedule":"0 * * * *"}}`},
		{"delete", http.MethodDelete, task, ""},
		{"attachment", http.MethodGet, task + "/attachments/att-1", ""},
		{"global stats", http.MethodGet, "/tasks/stats", ""},
		{"overview", http.MethodGet, "/tasks/overview", ""},
		{"counts", http.MethodGet, "/workspaces/" + errPathWorkspace + "/tasks/counts", ""},
	}
	errs := []struct {
		err  error
		want int
	}{
		{errPathDBDown, http.StatusInternalServerError},
		{base.ErrNotFound, http.StatusNotFound},
	}
	for _, tc := range cases {
		for _, e := range errs {
			t.Run(tc.name+"/"+e.err.Error(), func(t *testing.T) {
				// A server and a bus are there to be told nothing: a failed
				// write must not reach the agent or the stream.
				srv := &fakeWorkspaceServer{}
				bus := eventbus.New()
				ch := bus.Subscribe(1, errPathUser, errPathUser)
				app := errPathTaskApp(&handler{
					crud:       &errPathCrud{err: e.err},
					mcpManager: &fakeMCPManager{server: srv},
					bus:        bus,
				})

				resp, body := errPathDo(t, app, tc.method, tc.path, tc.body)
				if resp.StatusCode != e.want {
					t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, e.want, body)
				}
				if ct := resp.Header.Get("Content-Type"); ct != _mimeJSON {
					t.Errorf("Content-Type = %q, want %q", ct, _mimeJSON)
				}
				if e.err == errPathDBDown && strings.Contains(body, e.err.Error()) {
					t.Errorf("body leaks the internal error: %s", body)
				}
				if len(srv.calls) != 0 {
					t.Errorf("the agent was told %v about a write that failed", srv.calls)
				}
				if got := errPathEventType(t, ch); got != "" {
					t.Errorf("published %q for a write that failed", got)
				}
			})
		}
	}
}

func TestTaskRoutes_PublishWhatTheySucceededAt(t *testing.T) {
	task := "/workspaces/" + errPathWorkspace + "/tasks/" + errPathTask
	cases := []struct {
		name, method, path, body string
		want                     int
		event                    string
	}{
		{"get", http.MethodGet, task, "", http.StatusOK, ""},
		{"status", http.MethodPatch, task + "/status", `{"status":{"value":"completed"}}`, http.StatusOK, "status.updated"},
		{"order", http.MethodPatch, task + "/order", `{"order":{"value":1.5}}`, http.StatusOK, "task.updated"},
		{"move", http.MethodPatch, task + "/workspace", `{"workspace":{"value":"` + errPathOther + `"}}`, http.StatusOK, "task.deleted"},
		{"allow-all", http.MethodPatch, task + "/allow_all", `{"allowAll":{"value":true}}`, http.StatusOK, "task.updated"},
		{"schedule", http.MethodPut, task + "/scheduled", `{"task":{"title":"t","cronSchedule":"0 * * * *"}}`, http.StatusOK, "task.updated"},
		{"delete", http.MethodDelete, task, "", http.StatusNoContent, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bus := eventbus.New()
			ch := bus.Subscribe(1, errPathUser, errPathUser)
			app := errPathTaskApp(&handler{
				crud: &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 1, Title: "t", Status: "completed"}},
				bus:  bus,
			})

			resp, body := errPathDo(t, app, tc.method, tc.path, tc.body)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, tc.want, body)
			}
			if tc.want == http.StatusOK {
				var rs struct {
					Task struct {
						ID string `json:"id"`
					} `json:"task"`
				}
				if err := json.Unmarshal([]byte(body), &rs); err != nil || rs.Task.ID != errPathTask {
					t.Errorf("body = %s, want task %s", body, errPathTask)
				}
			}
			if got := errPathEventType(t, ch); got != tc.event {
				t.Errorf("published %q, want %q", got, tc.event)
			}
		})
	}
}

// A moved task leaves one workspace's stream and arrives in the other's.
func TestMoveTask_AnnouncesTheTaskInItsNewWorkspace(t *testing.T) {
	bus := eventbus.New()
	dest := bus.Subscribe(3, errPathUser, errPathUser)
	source := bus.Subscribe(1, errPathUser, errPathUser)
	app := errPathTaskApp(&handler{
		crud: &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 3}},
		bus:  bus,
	})

	resp, body := errPathDo(t, app, http.MethodPatch,
		"/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/workspace",
		`{"workspace":{"value":"`+errPathOther+`"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
	}
	if got := errPathEventType(t, dest); got != "task.created" {
		t.Errorf("destination heard %q, want task.created", got)
	}
	// Which workspace's copy of the task a browser is to drop.
	if got := string(<-source); !strings.Contains(got, `"workspaceId":"`+errPathWorkspace+`"`) {
		t.Errorf("source heard %s, want the workspace the task left", got)
	}
}

// The human's answer reaches the agent with the files it carries listed.
func TestRespondToTask_ListsTheAttachmentsForTheAgent(t *testing.T) {
	srv := &fakeWorkspaceServer{}
	app := errPathTaskApp(&handler{
		crud:       &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 1}},
		mcpManager: &fakeMCPManager{server: srv},
		bus:        eventbus.New(),
	})

	resp, body := errPathDo(t, app, http.MethodPost,
		"/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/respond",
		`{"response":{"action":"allow","text":"go ahead","attachments":[{"id":"att-1","filename":"log.txt","mimeType":"text/plain"}]}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
	}
	want := "[Response to task " + errPathTask + "] action=allow: go ahead\nAttachments:\n  - id=att-1 name=log.txt type=text/plain"
	if srv.notifiedContent != want {
		t.Errorf("agent was told %q, want %q", srv.notifiedContent, want)
	}
	if len(srv.notifiedAttachments) != 1 || srv.notifiedAttachments[0].ID != "att-1" {
		t.Errorf("attachments = %+v, want att-1", srv.notifiedAttachments)
	}
}

// A bare rejection starts no agent on the task it ended; one with words does.
func TestRespond_ABareRejectionTellsTheAgentNothing(t *testing.T) {
	for body, want := range map[string]string{
		`{"response":{"action":"reject"}}`:                    "",
		`{"response":{"action":"reject","text":"not today"}}`: "[Response to task " + errPathTask + "] action=reject: not today",
	} {
		srv := &fakeWorkspaceServer{}
		app := errPathTaskApp(&handler{
			crud:       &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 1}},
			mcpManager: &fakeMCPManager{server: srv},
			bus:        eventbus.New(),
		})
		resp, answer := errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/respond", body)
		if resp.StatusCode != http.StatusOK || srv.notifiedContent != want {
			t.Errorf("%s: %d %s, agent was told %q, want %q", body, resp.StatusCode, answer, srv.notifiedContent, want)
		}
		// Not named, one that waits is given to the agent a second time.
		if want != "" && !slices.Equal(srv.notifiedMessages, []int64{101}) {
			t.Errorf("%s: told of messages %v, want 101", body, srv.notifiedMessages)
		}
	}
}

// The agent that gave a person a task waits for the answer, words or none.
func TestRespond_ABareRejectionOfAPersonsTaskIsTold(t *testing.T) {
	srv := &fakeWorkspaceServer{}
	app := errPathTaskApp(&handler{
		crud:       &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 1, Assignee: "human"}},
		mcpManager: &fakeMCPManager{server: srv},
		bus:        eventbus.New(),
	})
	errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/respond", `{"response":{"action":"reject"}}`)
	if want := "[Response to task " + errPathTask + "] action=reject"; srv.notifiedContent != want {
		t.Errorf("agent was told %q, want %q", srv.notifiedContent, want)
	}
}

// A reply that reopened a completed task tells the agent so, last; one that
// did not says nothing of it.
func TestReply_TellsTheAgentItReopenedTheTask(t *testing.T) {
	base := map[string]struct{ path, body, want string }{
		"respond": {"/respond", `{"response":{"action":"text","text":"merge on green ci"}}`, "[Response to task " + errPathTask + "] action=text: merge on green ci"},
		"reply":   {"/reply", `{"reply":{"text":"merge on green ci"}}`, "[Reply to task " + errPathTask + "] merge on green ci"},
	}
	for name, c := range base {
		for _, reopened := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/reopened=%v", name, reopened), func(t *testing.T) {
				srv := &fakeWorkspaceServer{}
				app := errPathTaskApp(&handler{
					crud:       &errPathCrud{task: entity.Task{ID: 2, WorkspaceID: 1}, reopened: reopened},
					mcpManager: &fakeMCPManager{server: srv},
					bus:        eventbus.New(),
				})
				resp, body := errPathDo(t, app, http.MethodPost,
					"/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+c.path, c.body)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
				}
				want := c.want
				if reopened {
					want += "\nThis reply reopened the task (now ongoing); mark it completed again when done."
				}
				if srv.notifiedContent != want || !slices.Equal(srv.notifiedMessages, []int64{101}) {
					t.Errorf("agent was told %q of messages %v, want %q of 101", srv.notifiedContent, srv.notifiedMessages, want)
				}
			})
		}
	}
}

func TestGetAttachment_ServesTheFileUnderASafeName(t *testing.T) {
	app := errPathTaskApp(&handler{crud: &errPathCrud{attachment: &entity.GetAttachmentResponse{
		Data:     []byte("hello"),
		Filename: "notes.txt",
		MimeType: "text/plain",
	}}})

	resp, body := errPathDo(t, app, http.MethodGet,
		"/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/attachments/att-1", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if body != "hello" {
		t.Errorf("body = %q, want the file", body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain" {
		t.Errorf("Content-Type = %q, want text/plain", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != `inline; filename="notes.txt"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
	// Not kept by the browser's own cache, where signing out cannot reach it.
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", cc)
	}
}

// An add-on's files are a person's too, and kept by no cache of the browser's.
func TestSendFile_IsNotKeptByTheBrowser(t *testing.T) {
	app := fiber.New()
	app.Get("/f", func(c fiber.Ctx) error { return SendFile(c, "text/plain", "a.txt", []byte("x")) })

	resp, _ := errPathDo(t, app, http.MethodGet, "/f", "")
	if cc := resp.Header.Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", cc)
	}
}

func TestTaskStats_AnswerWithTheCounts(t *testing.T) {
	app := errPathTaskApp(&handler{crud: &errPathCrud{}})

	resp, body := errPathDo(t, app, http.MethodGet, "/tasks/stats", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if body != `{"pendingTasks":4,"scheduledTasks":2}` {
		t.Errorf("body = %s", body)
	}
}

func TestTaskOverview_AnswerWithEachWorkspace(t *testing.T) {
	app := errPathTaskApp(&handler{crud: &errPathCrud{}})

	resp, body := errPathDo(t, app, http.MethodGet, "/tasks/overview", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	want := `{"workspaces":[{"workspaceId":"00000000005","counts":{"ongoing":1},"tasks":[{"id":"00000000007","workspaceId":"00000000005","title":"t","status":"cron","assignee":"agent","cronSchedule":"0 9 * * *","createdAt":"2026-10-31T01:00:00Z","updatedAt":"2026-10-31T01:00:00Z"}]}]}`
	if body != want {
		t.Errorf("body = %s\nwant   %s", body, want)
	}
}

// verdictServer is a connected agent whose permission verdicts fail.
type verdictServer struct {
	*fakeWorkspaceServer
	err error
}

func (v verdictServer) SendPermissionVerdict(context.Context, entity.PermissionVerdict) error {
	return v.err
}

func TestSendPermissionVerdict_ErrorPaths(t *testing.T) {
	path := "/workspaces/" + errPathWorkspace + "/tasks/" + errPathTask + "/permission"
	cases := []struct {
		name   string
		body   string
		server workspaceServer
		want   int
	}{
		{"a body that is not JSON", `{`, &fakeWorkspaceServer{}, http.StatusBadRequest},
		{"no server for the workspace", `{"requestId":"r1","behavior":"allow"}`, nil, http.StatusNotFound},
		{"a request the server forgot", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, errors.New("permission request r1 not found (expired)")}, http.StatusGone},
		{"a decider that is not an extension", `{"requestId":"r1","behavior":"allow","decidedBy":"x"}`,
			verdictServer{&fakeWorkspaceServer{}, mcpctrl.ErrBadDecider}, http.StatusBadRequest},
		{"an extension asking to remember", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, mcpctrl.ErrExtensionCannotRemember}, http.StatusBadRequest},
		{"an agent that takes nothing now", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, mcpctrl.ErrVerdictHeld}, http.StatusConflict},
		{"an id more than one card has", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, mcpctrl.ErrAnswerOnCard}, http.StatusConflict},
		{"a task that is no longer here", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, mcpctrl.ErrTaskGone}, http.StatusConflict},
		{"a request refused as its task closed", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, entity.AnswerRefusal("This request was refused.")}, http.StatusConflict},
		{"a card named by no id", `{"messageId":"?","requestId":"r1","behavior":"allow"}`, &fakeWorkspaceServer{}, http.StatusBadRequest},
		{"any other failure", `{"requestId":"r1","behavior":"allow"}`,
			verdictServer{&fakeWorkspaceServer{}, errPathDBDown}, http.StatusInternalServerError},
		{"a verdict delivered", `{"requestId":"r1","behavior":"allow"}`, &fakeWorkspaceServer{}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := errPathTaskApp(&handler{
				crud:       &errPathCrud{access: true},
				mcpManager: &fakeMCPManager{server: tc.server},
			})
			resp, body := errPathDo(t, app, http.MethodPost, path, tc.body)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", resp.StatusCode, tc.want, body)
			}
			v, _ := tc.server.(verdictServer)
			if tc.want == http.StatusConflict && !strings.Contains(body, `"message":"`+v.err.Error()) {
				t.Errorf("the person is not told what became of the answer: %s", body)
			}
		})
	}
}

// An answer reaches the workspace's server with the card it names; one from
// before cards were named, without.
func TestSendPermissionVerdict_NamesTheCard(t *testing.T) {
	task := monoflake.IDFromBase62(errPathTask).Int64()
	for body, want := range map[string]entity.PermissionVerdict{
		`{"messageId":"` + monoflake.ID(77).String() + `","requestId":"r1","behavior":"allow","decidedBy":"guardrail"}`: {
			TaskID: task, CardID: 77, RequestID: "r1", Behavior: "allow", DecidedBy: "guardrail"},
		`{"requestId":"r1","behavior":"deny"}`: {TaskID: task, RequestID: "r1", Behavior: "deny"},
	} {
		srv := &fakeWorkspaceServer{}
		app := errPathTaskApp(&handler{crud: &errPathCrud{access: true}, mcpManager: &fakeMCPManager{server: srv}})
		resp, out := errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/permission", body)
		if resp.StatusCode != http.StatusOK || srv.verdict != want {
			t.Errorf("%s: status %d (%s), verdict %+v, want %+v", body, resp.StatusCode, out, srv.verdict, want)
		}
	}
}

func TestStopTask_ReportsWhatTheStopDid(t *testing.T) {
	srv := &fakeWorkspaceServer{stopOutcome: mcpctrl.StopOutcome{Stopped: true}}
	app := errPathTaskApp(&handler{
		crud:       &errPathCrud{access: true},
		mcpManager: &fakeMCPManager{server: srv},
	})

	resp, body := errPathDo(t, app, http.MethodPost,
		"/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/stop", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
	}
	if body != `{"approvalsDenied":0,"stopped":true}` {
		t.Errorf("body = %s", body)
	}
}

// A database that is away is no "nothing to stop", and no "too late": the
// person is told to try again.
func TestStopAndAnswerWhileTheTurnCannotBeRead(t *testing.T) {
	away := &pgconn.PgError{Code: "57P01"}
	app := errPathTaskApp(&handler{crud: &errPathCrud{access: true}, mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{
		stopOutcome: mcpctrl.StopOutcome{Err: away}, elicitErr: errors.New("not found (expired)"), elicitNotHeld: away}}})
	for path, body := range map[string]string{"/stop": "", "/elicitation": `{"requestId":"r1","action":"accept"}`} {
		if resp, b := errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+path, body); resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503 (body %s)", path, resp.StatusCode, b)
		}
	}
}

// The page closes the question, as for one closed past its deadline.
func TestAnAnswerThatClosesAQuestionLeftBehind(t *testing.T) {
	app := errPathTaskApp(&handler{crud: &errPathCrud{access: true}, mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{
		elicitErr: errors.New("not found (expired)"), elicitNotHeld: mcpctrl.ErrQuestionLeft}}})
	resp, b := errPathDo(t, app, http.MethodPost, "/workspaces/"+errPathWorkspace+"/tasks/"+errPathTask+"/elicitation", `{"requestId":"r1","action":"cancel"}`)
	if resp.StatusCode != http.StatusGone || !strings.Contains(b, `"closed":true`) {
		t.Errorf("status = %d, want 410 and closed (body %s)", resp.StatusCode, b)
	}
}

func TestRespondToElicitation_ServerPaths(t *testing.T) {
	path := "/workspaces/" + errPathWorkspace + "/tasks/" + errPathTask + "/elicitation"
	body := `{"requestId":"r1","action":"accept","content":{"answer":"yes"}}`

	t.Run("no server for the workspace", func(t *testing.T) {
		app := errPathTaskApp(&handler{crud: &errPathCrud{access: true}, mcpManager: &fakeMCPManager{}})
		if resp, b := errPathDo(t, app, http.MethodPost, path, body); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body %s)", resp.StatusCode, b)
		}
	})

	t.Run("an answer delivered", func(t *testing.T) {
		app := errPathTaskApp(&handler{
			crud:       &errPathCrud{access: true},
			mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{}},
		})
		if resp, b := errPathDo(t, app, http.MethodPost, path, body); resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, b)
		}
	})

	t.Run("a question nobody can close", func(t *testing.T) {
		// The agent has gone, and closing the question failed too: still gone,
		// but nothing was closed and nothing is announced.
		bus := eventbus.New()
		ch := bus.Subscribe(1, errPathUser, errPathUser)
		app := errPathTaskApp(&handler{
			crud:       &errPathCrud{access: true, closeErr: errPathDBDown},
			mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{elicitErr: errors.New("nobody waiting")}},
			bus:        bus,
		})
		resp, b := errPathDo(t, app, http.MethodPost, path, body)
		if resp.StatusCode != http.StatusGone {
			t.Fatalf("status = %d, want 410 (body %s)", resp.StatusCode, b)
		}
		if strings.Contains(b, `"closed"`) {
			t.Errorf("body = %s, claims a close that did not happen", b)
		}
		if got := errPathEventType(t, ch); got != "" {
			t.Errorf("published %q", got)
		}
	})
}

// The stream opens with a comment naming the workspace and then carries what
// the bus publishes for it, framed as server-sent events.
func TestSSEEvents(t *testing.T) {
	path := "/workspaces/" + errPathWorkspace + "/events"

	t.Run("refuses a caller without access", func(t *testing.T) {
		app := errPathTaskApp(&handler{crud: &errPathCrud{access: false}, bus: eventbus.New()})
		if resp, b := errPathDo(t, app, http.MethodGet, path, ""); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body %s)", resp.StatusCode, b)
		}
	})

	t.Run("streams the workspace's events", func(t *testing.T) {
		h := &handler{crud: &errPathCrud{access: true}, bus: eventbus.New()}
		app := fiber.New()
		// The stream never ends on its own, so the route reads the first two
		// frames itself and answers with them, which also closes the stream.
		app.Get("/workspaces/:id/events", func(c fiber.Ctx) error {
			signedin.Set(c, errPathUser, errPathUser)
			if err := h.sseEvents()(c); err != nil {
				return err
			}
			stream := c.RequestCtx().Response.BodyStream()
			if stream == nil {
				return errors.New("no stream was opened")
			}
			if d, ok := stream.(interface{ SetReadDeadline(time.Time) error }); ok {
				_ = d.SetReadDeadline(time.Now().Add(5 * time.Second))
			}
			r := bufio.NewReader(stream)
			hello, err := readSSEFrame(r)
			if err != nil {
				return err
			}
			h.bus.Publish(1, errPathUser, eventbus.Event{Type: "task.updated", Payload: map[string]string{"id": errPathTask}})
			evt, err := readSSEFrame(r)
			if err != nil {
				return err
			}
			c.RequestCtx().Response.SetBodyString(hello + evt)
			return nil
		})

		resp, body := errPathDo(t, app, http.MethodGet, path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", resp.StatusCode, body)
		}
		if ct := resp.Header.Get("Content-Type"); ct != _mimeEventStream {
			t.Errorf("Content-Type = %q, want %q", ct, _mimeEventStream)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("Cache-Control = %q, want no-cache", cc)
		}
		if xab := resp.Header.Get("X-Accel-Buffering"); xab != "no" {
			t.Errorf("X-Accel-Buffering = %q, want no", xab)
		}
		want := ": connected to workspace " + errPathWorkspace + " events\n\n" +
			`data: {"type":"task.updated","payload":{"id":"` + errPathTask + `"}}` + "\n\n"
		if body != want {
			t.Errorf("body = %q, want %q", body, want)
		}
	})
}

// A stream of a person on another account ends when the person is deleted.
func TestSSEEventsEndForADeletedPersonOnAnotherAccount(t *testing.T) {
	h := &handler{crud: &errPathCrud{access: true}, bus: eventbus.New()}
	app := fiber.New()
	app.Get("/workspaces/:id/events", func(c fiber.Ctx) error {
		signedin.Set(c, "person", errPathUser)
		if err := h.sseEvents()(c); err != nil {
			return err
		}
		stream := c.RequestCtx().Response.BodyStream()
		if d, ok := stream.(interface{ SetReadDeadline(time.Time) error }); ok {
			_ = d.SetReadDeadline(time.Now().Add(5 * time.Second))
		}
		r := bufio.NewReader(stream)
		if _, err := readSSEFrame(r); err != nil {
			return err
		}
		h.bus.CloseUser("person")
		if _, err := readSSEFrame(r); !errors.Is(err, io.EOF) {
			return fmt.Errorf("the stream did not end: %w", err)
		}
		c.RequestCtx().Response.SetBodyString("ended")
		return nil
	})
	if _, body := errPathDo(t, app, http.MethodGet, "/workspaces/"+errPathWorkspace+"/events", ""); body != "ended" {
		t.Error(body)
	}
}

// readSSEFrame reads one server-sent event: everything up to its blank line.
func readSSEFrame(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		b.WriteString(line)
		if err != nil {
			return b.String(), err
		}
		if line == "\n" {
			return b.String(), nil
		}
	}
}

// gonePeer takes ok writes and then fails every one after, as fasthttp's pipe
// does once the client has disconnected.
type gonePeer struct {
	ok  int
	got strings.Builder
}

func (p *gonePeer) Write(b []byte) (int, error) {
	if p.ok == 0 {
		return 0, io.ErrClosedPipe
	}
	p.ok--
	return p.got.Write(b)
}

// streamEventsReturns runs streamEvents and fails the test if it is still
// writing after five seconds.
func streamEventsReturns(t *testing.T, p *gonePeer, ch <-chan []byte, keepalive time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		streamEvents(bufio.NewWriter(p), errPathWorkspace, ch, nil, keepalive)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream kept running")
	}
}

// A stream ends as soon as the client is gone, so the handler releases its
// bus subscription instead of holding it until the process exits.
func TestStreamEvents(t *testing.T) {
	hello := ": connected to workspace " + errPathWorkspace + " events\n\n"

	t.Run("ends when the bus closes the channel", func(t *testing.T) {
		ch := make(chan []byte, 1)
		ch <- []byte("data: x\n\n")
		close(ch)
		p := &gonePeer{ok: 10}
		streamEventsReturns(t, p, ch, time.Hour)
		if got := p.got.String(); got != hello+"data: x\n\n" {
			t.Errorf("wrote %q", got)
		}
	})

	t.Run("ends when the client is gone before the opening line", func(t *testing.T) {
		p := &gonePeer{}
		streamEventsReturns(t, p, make(chan []byte), time.Hour)
		if got := p.got.String(); got != "" {
			t.Errorf("wrote %q", got)
		}
	})

	t.Run("ends when an event cannot be written", func(t *testing.T) {
		ch := make(chan []byte, 1)
		ch <- []byte("data: x\n\n")
		p := &gonePeer{ok: 1}
		streamEventsReturns(t, p, ch, time.Hour)
		if got := p.got.String(); got != hello {
			t.Errorf("wrote %q", got)
		}
	})

	t.Run("an idle stream finds out from its keepalive", func(t *testing.T) {
		p := &gonePeer{ok: 2}
		streamEventsReturns(t, p, make(chan []byte), time.Millisecond)
		if got := p.got.String(); got != hello+": agentrq\n\n" {
			t.Errorf("wrote %q", got)
		}
	})
}
