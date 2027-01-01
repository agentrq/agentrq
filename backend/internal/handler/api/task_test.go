// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// isASCII reports whether every byte is one a header value may legally carry.
// This is the property that actually matters: the desktop client's HTTP stack
// refuses a header containing anything above 255 rather than mangling it, and
// refusing crashed its main process.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7e || s[i] < 0x20 {
			return false
		}
	}
	return true
}

func TestContentDisposition_PlainNameIsLeftAlone(t *testing.T) {
	got := contentDisposition("inline", "report.pdf")

	if want := `inline; filename="report.pdf"`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if strings.Contains(got, "filename*") {
		t.Errorf("an ASCII name needs no extended form, got %q", got)
	}
}

func TestContentDisposition_MacOSScreenshotDoesNotEscapeIntoTheHeader(t *testing.T) {
	// The exact filename from the crash report. The space before PM is U+202F
	// NARROW NO-BREAK SPACE, which is what macOS puts there, and the old
	// fmt.Sprintf copied it straight into the header at index 50 -- the index
	// and the code point 8239 both named in the reported TypeError.
	name := "Screenshot 2026-08-30 at 5.51.27 PM.png"

	got := contentDisposition("inline", name)

	if !isASCII(got) {
		t.Fatalf("header value is not ASCII: %q", got)
	}
	if !strings.Contains(got, `filename="Screenshot 2026-08-30 at 5.51.27_PM.png"`) {
		t.Errorf("expected a readable ASCII fallback, got %q", got)
	}
	// %E2%80%AF is U+202F encoded as UTF-8, so a client that understands the
	// extended form still recovers the exact name.
	if !strings.Contains(got, "filename*=UTF-8''Screenshot%202026-08-30%20at%205.51.27%E2%80%AFPM.png") {
		t.Errorf("expected the exact name in extended form, got %q", got)
	}
}

func TestContentDisposition_RejectsHeaderInjection(t *testing.T) {
	// A quote used to close the parameter early and let the rest of the
	// filename be read as parameters of its own.
	got := contentDisposition("inline", `evil".png`)

	if strings.Contains(got, `evil".png`) {
		t.Errorf("quote survived into the header: %q", got)
	}
	if !strings.Contains(got, `filename="evil_.png"`) {
		t.Errorf("expected the quote replaced, got %q", got)
	}
}

func TestContentDisposition_RejectsHeaderSplitting(t *testing.T) {
	// A carriage return would end the header and start another.
	got := contentDisposition("inline", "a\r\nX-Injected: yes.png")

	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("header value contains a line break: %q", got)
	}
	if !isASCII(got) {
		t.Fatalf("header value is not ASCII: %q", got)
	}
}

func TestContentDisposition_BackslashIsNeutralised(t *testing.T) {
	// Inside a quoted string a backslash escapes whatever follows it, so a name
	// ending in one would escape the closing quote.
	got := contentDisposition("inline", `back\slash.png`)

	if !strings.Contains(got, `filename="back_slash.png"`) {
		t.Errorf("expected the backslash replaced, got %q", got)
	}
}

func TestContentDisposition_NamesWithNothingUsableStillGetOne(t *testing.T) {
	// A name made entirely of characters that cannot appear in the header would
	// otherwise produce filename="", which some clients treat as no name at all.
	got := contentDisposition("inline", "日本語")

	if !strings.Contains(got, `filename="___"`) {
		t.Errorf("expected placeholder characters, got %q", got)
	}
	if !strings.Contains(got, "filename*=UTF-8''%E6%97%A5%E6%9C%AC%E8%AA%9E") {
		t.Errorf("expected the exact name in extended form, got %q", got)
	}
}

func TestContentDisposition_EmptyName(t *testing.T) {
	if want := `inline; filename="download"`; contentDisposition("inline", "") != want {
		t.Errorf("got %q, want %q", contentDisposition("inline", ""), want)
	}
}

func TestRFC5987Encode_LeavesOnlyAttrCharsAlone(t *testing.T) {
	// Percent-encoding more than necessary is harmless; encoding less is not.
	// ~ is an attr-char in RFC 5987 section 3.2.1, so it stays as it is.
	if got, want := rfc5987Encode("a-b_c.d~1"), "a-b_c.d~1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	// ; and = would be read as parameter syntax, so they must not survive.
	if got, want := rfc5987Encode("a;b=c"), "a%3Bb%3Dc"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := rfc5987Encode("a b"), "a%20b"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A slash command only reaches an ACP agent if it leads the prompt text, so the
// envelope that gives an ordinary reply its context is precisely what stops a
// command being one. These pin which replies lose it.
func TestReplyChannelContent(t *testing.T) {
	const taskID = int64(1234)
	envelope := "[Reply to task " + monoflake.ID(taskID).String() + "] "

	advertised := &agentlink.CommandsSnapshot{
		Commands: []agentlink.Command{
			{Name: "compact", Description: "Shorten the context"},
			{Name: "web", Hint: "query"},
		},
	}

	t.Run("delivers an advertised command bare", func(t *testing.T) {
		if got := replyChannelContent(taskID, "/compact", nil, advertised); got != "/compact" {
			t.Errorf("got %q, want the command alone", got)
		}
	})

	t.Run("keeps the command's argument with it", func(t *testing.T) {
		const text = "/web agent client protocol"
		if got := replyChannelContent(taskID, text, nil, advertised); got != text {
			t.Errorf("got %q, want %q", got, text)
		}
	})

	t.Run("trims leading whitespace so the command still leads the prompt", func(t *testing.T) {
		if got := replyChannelContent(taskID, "  /compact", nil, advertised); got != "/compact" {
			t.Errorf("got %q, want the command at the start", got)
		}
	})

	t.Run("keeps the envelope for a path that only looks like a command", func(t *testing.T) {
		// The guard that matters: these are ordinary sentences, and delivering
		// them stripped of their task context would be a silent loss.
		for _, text := range []string{
			"/Users/mt/thing is broken",
			"/etc/hosts looks wrong",
			"/compactify the logs",
			"/",
			"/ compact",
		} {
			want := envelope + text
			if got := replyChannelContent(taskID, text, nil, advertised); got != want {
				t.Errorf("%q: got %q, want the envelope kept", text, got)
			}
		}
	})

	t.Run("keeps the envelope for ordinary text", func(t *testing.T) {
		const text = "please compact the context"
		want := envelope + text
		if got := replyChannelContent(taskID, text, nil, advertised); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("keeps the envelope when no agent has advertised anything", func(t *testing.T) {
		// Anything that is not an ACP agent reports nothing, so nothing about
		// its behaviour changes.
		want := envelope + "/compact"
		if got := replyChannelContent(taskID, "/compact", nil, nil); got != want {
			t.Errorf("got %q, want the envelope kept", got)
		}
		empty := &agentlink.CommandsSnapshot{}
		if got := replyChannelContent(taskID, "/compact", nil, empty); got != want {
			t.Errorf("with an empty list: got %q, want the envelope kept", got)
		}
	})

	t.Run("matches the advertised name exactly", func(t *testing.T) {
		// The agent matches what it advertised; a near miss is not a command.
		for _, text := range []string{"/Compact", "/COMPACT", "/compac"} {
			want := envelope + text
			if got := replyChannelContent(taskID, text, nil, advertised); got != want {
				t.Errorf("%q: got %q, want the envelope kept", text, got)
			}
		}
	})

	t.Run("lists an attachment's link when it has one", func(t *testing.T) {
		got := formatAttachments([]entity.Attachment{
			{ID: "att-1", Filename: "log.txt", MimeType: "text/plain"},
			{ID: "att-2", Filename: "a.png", MimeType: "image/png", URL: "https://cdn/attachments/att-2"},
		})
		want := "Attachments:\n  - id=att-1 name=log.txt type=text/plain\n  - id=att-2 name=a.png type=image/png url=https://cdn/attachments/att-2"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("lists attachments after the message in both branches", func(t *testing.T) {
		atts := []entity.Attachment{{ID: "att-1", Filename: "log.txt", MimeType: "text/plain"}}
		listed := formatAttachments(atts)
		if listed == "" {
			t.Fatal("expected the attachment to be listed")
		}

		// After a bare command, the listing is on its own line, so it never
		// comes between the command and the start of the prompt.
		got := replyChannelContent(taskID, "/compact", atts, advertised)
		if got != "/compact\n"+listed {
			t.Errorf("command branch: got %q", got)
		}

		got = replyChannelContent(taskID, "look at this", atts, advertised)
		if got != envelope+"look at this\n"+listed {
			t.Errorf("envelope branch: got %q", got)
		}
	})
}

// mockCrudCreateTask is a crud.Controller that answers exactly CreateTask and
// ListTasks — everything createTask's immediate-notify branch needs — and
// panics on anything else, which is the point of embedding the real interface
// with nothing behind it.
type mockCrudCreateTask struct {
	crud.Controller
	createTaskFunc func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error)
	listTasksFunc  func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error)
}

func (m *mockCrudCreateTask) CreateTask(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	return m.createTaskFunc(ctx, req)
}

// ListTasks honours the request's status filter and limit, because the handler
// now relies on the query to do the filtering rather than sifting the rows
// itself. A double that handed back every task whatever was asked for would
// let a handler that forgot its filter pass.
func (m *mockCrudCreateTask) ListTasks(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	rs, err := m.listTasksFunc(ctx, req)
	if err != nil || rs == nil {
		return rs, err
	}
	if len(req.Status) == 0 && req.Limit == 0 {
		return rs, nil
	}
	wanted := make(map[string]bool, len(req.Status))
	for _, s := range req.Status {
		wanted[s] = true
	}
	kept := make([]entity.Task, 0, len(rs.Tasks))
	for _, t := range rs.Tasks {
		if len(wanted) > 0 && !wanted[t.Status] {
			continue
		}
		if req.Limit > 0 && len(kept) == req.Limit {
			break
		}
		kept = append(kept, t)
	}
	return &entity.ListTasksResponse{Tasks: kept}, nil
}

// A human creating a task for an idle agent is the common case, and the one
// that used to skip clearing entirely: createTask pushed the task straight
// over the MCP channel and left ClearContext for StartPoller's next tick,
// up to sixty seconds later, to act on — which is a /clear arriving after the
// task it was meant to precede. It must now clear before it notifies, exactly
// like the poller does. The push itself is recorded nowhere: the poller goes
// on offering the task until the agent takes it, and prepareTerminalFor is what
// keeps the clear behind those repeats from happening twice.
func TestCreateTask_ClearsBeforeNotifyingWhenPushedImmediately(t *testing.T) {
	app := fiber.New()
	created := entity.Task{
		ID:           42,
		WorkspaceID:  1,
		CreatedBy:    "human",
		Assignee:     "agent",
		Status:       "notstarted",
		Title:        "Investigate the flake",
		Body:         "It only reproduces on CI.",
		ClearContext: true,
	}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			// Nothing else ongoing or pending: the new task is the only row,
			// so the immediate-push branch fires rather than deferring to
			// the poller.
			return &entity.ListTasksResponse{Tasks: []entity.Task{created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Investigate the flake","body":"It only reproduces on CI.","createdBy":"human","assignee":"agent","clearContext":true}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	wantCalls := []string{"PrepareTerminalForTask", "SendChannelNotification"}
	if strings.Join(srv.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls = %v, want %v in that order", srv.calls, wantCalls)
	}
	if srv.clearedTaskID != created.ID || !srv.clearContextWanted {
		t.Errorf("cleared task %d wanted=%v, want task %d wanted=true", srv.clearedTaskID, srv.clearContextWanted, created.ID)
	}
	if srv.notifiedTaskID != created.ID {
		t.Errorf("notified task %d, want %d", srv.notifiedTaskID, created.ID)
	}
}

// A task that did not ask for a clean slate still gets pushed immediately —
// it just skips the clear itself, same as prepareTerminalFor's own rule.
func TestCreateTask_SkipsClearWhenTheTaskDidNotAskForIt(t *testing.T) {
	app := fiber.New()
	created := entity.Task{
		ID:          43,
		WorkspaceID: 1,
		CreatedBy:   "human",
		Assignee:    "agent",
		Status:      "notstarted",
		Title:       "Small follow-up",
	}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			return &entity.ListTasksResponse{Tasks: []entity.Task{created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Small follow-up","createdBy":"human","assignee":"agent"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if _, err := app.Test(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if srv.clearContextWanted {
		t.Error("asked to clear a task that never requested one")
	}
	wantCalls := []string{"PrepareTerminalForTask", "SendChannelNotification"}
	if strings.Join(srv.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls = %v, want %v (prepareTerminalFor's own no-op branch decides whether to actually clear, not the handler)", srv.calls, wantCalls)
	}
}

// The reported bug, at the handler end (task 0j1wvKhUB5V). A task already
// waiting in the queue used to suppress the push for the task created behind
// it — and StartPoller only ever offered the queue's oldest task, so the newer
// one was never sent by anything. One task the agent ignored hid every task
// created after it.
func TestCreateTask_PushesEvenWhenAnotherTaskIsAlreadyPending(t *testing.T) {
	app := fiber.New()
	created := entity.Task{
		ID:          47,
		WorkspaceID: 1,
		CreatedBy:   "human",
		Assignee:    "agent",
		Status:      "notstarted",
		Title:       "Created behind a stuck one",
	}
	stuck := entity.Task{ID: 46, WorkspaceID: 1, Assignee: "agent", Status: "notstarted", Title: "Never picked up"}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			return &entity.ListTasksResponse{Tasks: []entity.Task{stuck, created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Created behind a stuck one","createdBy":"human","assignee":"agent"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if _, err := app.Test(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if srv.notifiedTaskID != created.ID {
		t.Fatalf("notified task %d, want %d — a queued task must not hide the one created behind it", srv.notifiedTaskID, created.ID)
	}
}

// The reported bug (task 0jWEFPFSVzF): a task the human created for themselves
// was pushed to the agent anyway, and the agent started working on it.
func TestCreateTask_DoesNotPushATaskAssignedToTheHuman(t *testing.T) {
	app := fiber.New()
	created := entity.Task{ID: 60, WorkspaceID: 1, CreatedBy: "human", Assignee: "human", Status: "notstarted", Title: "Mine to do"}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			return &entity.ListTasksResponse{Tasks: []entity.Task{created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Mine to do","createdBy":"human","assignee":"human"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	if len(srv.calls) != 0 {
		t.Fatalf("agent was contacted for a human task: %v", srv.calls)
	}
}

// Still held back while the agent is actually working: that one is not a
// starvation risk, because the poller offers the queue again the moment the
// ongoing task is done.
func TestCreateTask_DoesNotPushWhileAnotherTaskIsOngoing(t *testing.T) {
	app := fiber.New()
	created := entity.Task{
		ID:          48,
		WorkspaceID: 1,
		CreatedBy:   "human",
		Assignee:    "agent",
		Status:      "notstarted",
		Title:       "Created mid-work",
	}
	working := entity.Task{ID: 49, WorkspaceID: 1, Assignee: "agent", Status: "ongoing", Title: "In progress"}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			return &entity.ListTasksResponse{Tasks: []entity.Task{working, created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Created mid-work","createdBy":"human","assignee":"agent"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if _, err := app.Test(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(srv.calls) != 0 {
		t.Fatalf("calls = %v, want none while another task is ongoing", srv.calls)
	}
}

// An idle agent is handed the task at once, and finding out whether it is
// idle is a bounded count of ongoing tasks rather than a fetch of the
// workspace.
func TestCreateTask_PushesWhenNoTaskIsOngoing(t *testing.T) {
	app := fiber.New()
	created := entity.Task{ID: 50, WorkspaceID: 1, CreatedBy: "human", Assignee: "agent", Status: "notstarted", Title: "Next"}
	var asked entity.ListTasksRequest
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			asked = req
			return &entity.ListTasksResponse{}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Next","createdBy":"human","assignee":"agent"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if _, err := app.Test(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if srv.notifiedTaskID != created.ID {
		t.Fatalf("notified task %d, want %d — nothing is ongoing", srv.notifiedTaskID, created.ID)
	}
	// The query has to do the work: the status named, and bounded rather
	// than fetching the workspace to count one row.
	if len(asked.Status) != 1 || asked.Status[0] != "ongoing" {
		t.Errorf("asked for status %v, want exactly [ongoing]", asked.Status)
	}
	if asked.Limit != 2 {
		t.Errorf("asked for limit %d, want 2 (one ongoing task, plus one for the task being created)", asked.Limit)
	}
}

// A task created directly as ongoing does not count itself out of its own
// push. It sorts first on this query's `updated_at desc`, which is why two
// rows are asked for — a single row would return only this task and read as
// an agent already busy.
func TestCreateTask_DoesNotCountTheNewTaskAsOngoing(t *testing.T) {
	app := fiber.New()
	created := entity.Task{ID: 56, WorkspaceID: 1, CreatedBy: "human", Assignee: "agent", Status: "ongoing", Title: "Starts as ongoing"}
	crudCtrl := &mockCrudCreateTask{
		createTaskFunc: func(ctx context.Context, req entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
			return &entity.CreateTaskResponse{Task: created}, nil
		},
		listTasksFunc: func(ctx context.Context, req entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
			// The only ongoing task in the workspace is the one just created.
			return &entity.ListTasksResponse{Tasks: []entity.Task{created}}, nil
		},
	}
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Post("/api/v1/workspaces/:id/tasks", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.createTask()(c)
	})

	body := `{"task":{"title":"Starts as ongoing","createdBy":"human","assignee":"agent","status":"ongoing"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if _, err := app.Test(req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if srv.notifiedTaskID != created.ID {
		t.Fatalf("notified task %d, want %d — the new task must not block its own push", srv.notifiedTaskID, created.ID)
	}
}

// mockCrudUpdateTaskAssignee answers exactly UpdateTaskAssignee.
type mockCrudUpdateTaskAssignee struct {
	crud.Controller
	updateTaskAssigneeFunc func(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error)
}

func (m *mockCrudUpdateTaskAssignee) UpdateTaskAssignee(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
	return m.updateTaskAssigneeFunc(ctx, req)
}

// Reassigning a task to the agent is the same kind of immediate push as
// createTask's, on a task that may equally have asked for a clean slate, so
// it has to clear first for the same reason.
func TestUpdateTaskAssignee_ClearsBeforeNotifyingWhenReassignedToAgent(t *testing.T) {
	app := fiber.New()
	reassigned := entity.Task{ID: 44, WorkspaceID: 1, Title: "Pick this back up", ClearContext: true, AgentNoteID: 3}
	crudCtrl := &mockCrudUpdateTaskAssignee{
		updateTaskAssigneeFunc: func(ctx context.Context, req entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
			return &entity.UpdateTaskAssigneeResponse{Task: reassigned}, nil
		},
	}
	srv := &fakeWorkspaceServer{notes: "Keep me posted."}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}

	app.Patch("/api/v1/workspaces/:id/tasks/:taskID/assignee", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.updateTaskAssignee()(c)
	})

	req := httptest.NewRequest(
		http.MethodPatch,
		"/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(44).String()+"/assignee",
		strings.NewReader(`{"assignee":{"value":"agent"}}`),
	)
	req.Header.Set("Content-Type", "application/json")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	wantCalls := []string{"PrepareTerminalForTask", "SendChannelNotification"}
	if strings.Join(srv.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("calls = %v, want %v in that order", srv.calls, wantCalls)
	}
	if srv.clearedTaskID != reassigned.ID || !srv.clearContextWanted {
		t.Errorf("cleared task %d wanted=%v, want task %d wanted=true", srv.clearedTaskID, srv.clearContextWanted, reassigned.ID)
	}
	// The workspace's notes go with the push: a task reassigned while ongoing
	// is read back without them.
	if want := reassignedTaskContent(reassigned) + "\n\nKeep me posted."; srv.notifiedContent != want {
		t.Errorf("pushed %q, want %q", srv.notifiedContent, want)
	}
	if len(srv.handedOver) != 1 || srv.handedOver[0] != [2]int64{44, 3} {
		t.Errorf("handed over %v, want task 44 with note 3", srv.handedOver)
	}
}

// No agent is given a paused task, so none loses its context for one.
func TestAPausedTaskIsHandedToNoAgent(t *testing.T) {
	paused := entity.Task{ID: 44, WorkspaceID: 1, Assignee: "agent", Status: "paused", ClearContext: true}
	srv := &fakeWorkspaceServer{}
	h := &handler{mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New(), crud: &mockCrudUpdateTaskAssignee{
		updateTaskAssigneeFunc: func(context.Context, entity.UpdateTaskAssigneeRequest) (*entity.UpdateTaskAssigneeResponse, error) {
			return &entity.UpdateTaskAssigneeResponse{Task: paused}, nil
		},
	}}
	h.offerHumanTask(t.Context(), monoflake.ID(100).String(), paused)
	app := fiber.New()
	app.Patch("/api/v1/workspaces/:id/tasks/:taskID/assignee", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.updateTaskAssignee()(c)
	})
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(44).String()+"/assignee",
		strings.NewReader(`{"assignee":{"value":"agent"}}`))
	req.Header.Set("Content-Type", "application/json")
	if resp, err := app.Test(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("answered %+v, %v", resp, err)
	}
	if len(srv.calls) != 0 {
		t.Errorf("the agent was sent %v", srv.calls)
	}
}

// mockCrudSavesAttachments saves the files a response or reply carries the way
// the controller does: in place, giving each the link it is read at.
type mockCrudSavesAttachments struct {
	crud.Controller
}

func savedInPlace(atts []entity.Attachment) {
	for i := range atts {
		atts[i].URL = "https://h/storage/" + atts[i].Filename
	}
}

func (m *mockCrudSavesAttachments) RespondToTask(ctx context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	savedInPlace(req.Attachments)
	return &entity.RespondToTaskResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

func (m *mockCrudSavesAttachments) ReplyToTask(ctx context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	savedInPlace(req.Attachments)
	return &entity.ReplyToTaskResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

// A response or reply hands the agent its files as saved, links and all, not
// only as lines of text.
func TestRespondAndReplyPushTheFilesTheyCarry(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		route      func(h *handler) fiber.Handler
	}{
		{"respond", `{"response":{"action":"text","text":"see","attachments":[{"filename":"a.png","mimeType":"image/png","data":"cG5n"}]}}`, (*handler).respondToTask},
		{"reply", `{"reply":{"text":"see","attachments":[{"filename":"a.png","mimeType":"image/png","data":"cG5n"}]}}`, (*handler).replyToTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := fiber.New()
			srv := &fakeWorkspaceServer{}
			h := &handler{crud: &mockCrudSavesAttachments{}, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}
			app.Post("/api/v1/workspaces/:id/tasks/:taskID", func(c fiber.Ctx) error {
				signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
				return tc.route(h)(c)
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(7).String(), strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")

			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("got %v, %v; want 200", resp, err)
			}
			if len(srv.notifiedAttachments) != 1 || srv.notifiedAttachments[0].URL != "https://h/storage/a.png" {
				t.Fatalf("pushed %+v, want a.png with its link", srv.notifiedAttachments)
			}
		})
	}
}

// mockCrudHasIt already has every message.
type mockCrudHasIt struct {
	crud.Controller
}

func (m *mockCrudHasIt) RespondToTask(_ context.Context, req entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	return &entity.RespondToTaskResponse{Task: entity.Task{ID: req.TaskID, Title: req.ClientKey}, Duplicate: true}, nil
}

// A message sent again, since its answer was lost, is answered like the first
// one, and the agent and the open pages hear nothing.
func TestRespondToTask_TellsNobodyTwice(t *testing.T) {
	app := fiber.New()
	srv, bus := &fakeWorkspaceServer{}, eventbus.New()
	events := bus.Subscribe(1, monoflake.ID(100).String(), monoflake.ID(100).String())
	h := &handler{crud: &mockCrudHasIt{}, mcpManager: &fakeMCPManager{server: srv}, bus: bus}
	app.Post("/api/v1/workspaces/:id/tasks/:taskID", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.respondToTask()(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(7).String(), strings.NewReader(`{"response":{"action":"text","text":"see","clientKey":"k1"}}`))
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("got %v, %v; want 200", resp, err)
	}
	if body, _ := io.ReadAll(resp.Body); !strings.Contains(string(body), `"title":"k1"`) {
		t.Errorf("answered %s, want the task", body)
	}
	if len(srv.calls) != 0 || srv.notifiedContent != "" || len(events) != 0 {
		t.Errorf("told somebody: %v, %q, %d events", srv.calls, srv.notifiedContent, len(events))
	}
}
