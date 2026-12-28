// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type mockCrudElicitation struct {
	mockCrudWorkspaceAccess
	closeFunc func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error)
}

func (m *mockCrudElicitation) CloseExpiredElicitation(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
	return m.closeFunc(ctx, req)
}

func postElicitationAnswer(t *testing.T, closeFunc func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error), held ...bool) (int, elicitationError, []byte) {
	t.Helper()
	return postElicitationAnswerOf(t, errors.New("elicitation request not found (expired)"), closeFunc, held...)
}

// postElicitationAnswerOf answers request "req-1" on task 2 of workspace 1 to a
// server nobody is waiting on, and returns the status, the error text and
// what the workspace's event stream received.
func postElicitationAnswerOf(t *testing.T, refused error, closeFunc func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error), held ...bool) (int, elicitationError, []byte) {
	t.Helper()
	userID := monoflake.ID(100).String()
	crudCtrl := &mockCrudElicitation{closeFunc: closeFunc}
	crudCtrl.checkWorkspaceAccessFunc = func(ctx context.Context, id int64, userID string) (bool, error) { return true, nil }
	bus := eventbus.New()
	events := bus.Subscribe(1, userID, userID)
	h := &handler{
		crud:       crudCtrl,
		mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{elicitHeld: len(held) > 0, elicitErr: refused}},
		bus:        bus,
	}
	app := fiber.New()
	app.Post("/api/v1/workspaces/:id/tasks/:taskID/elicitation", func(c fiber.Ctx) error {
		signedin.Set(c, userID, userID)
		return h.respondToElicitation()(c)
	})

	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(2).String()+"/elicitation",
		bytes.NewBufferString(`{"requestId":"req-1","action":"decline"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var body elicitationError
	_ = json.NewDecoder(resp.Body).Decode(&body)

	var published []byte
	select {
	case published = <-events:
	default:
	}
	return resp.StatusCode, body, published
}

type elicitationError struct {
	Error  string `json:"error"`
	Closed bool   `json:"closed"`
}

// An answer nobody waits for, to a question past its deadline, closes the
// question, so the human is not left with buttons that can only fail.
func TestRespondToElicitation_ClosesAnExpiredQuestion(t *testing.T) {
	var got entity.CloseExpiredElicitationRequest
	status, body, published := postElicitationAnswer(t, func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		got = req
		return &entity.CloseExpiredElicitationResponse{Closed: true, Task: entity.Task{ID: 2, WorkspaceID: 1}}, nil
	})
	if status != http.StatusGone {
		t.Fatalf("expected 410, got %d", status)
	}
	if got.WorkspaceID != 1 || got.TaskID != 2 || got.UserID != monoflake.ID(100).String() || got.RequestID != "req-1" {
		t.Errorf("unexpected close request: %+v", got)
	}
	if !body.Closed || !strings.Contains(body.Error, "closed now") {
		t.Errorf("expected the error to say the question is closed, got %+v", body)
	}
	if !strings.Contains(string(published), "task.updated") {
		t.Errorf("expected a task.updated event, got %q", published)
	}
}

// An answer to a question its task's close cancelled says so.
func TestRespondToElicitation_SaysTheTaskClosed(t *testing.T) {
	status, body, published := postElicitationAnswer(t, func(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		return &entity.CloseExpiredElicitationResponse{Closed: true, TaskClosed: "rejected", Task: entity.Task{ID: 2, WorkspaceID: 1}}, nil
	})
	if status != http.StatusGone || !body.Closed || !strings.Contains(body.Error, "task was rejected") {
		t.Errorf("got %d %+v", status, body)
	}
	if !strings.Contains(string(published), "task.updated") {
		t.Errorf("expected a task.updated event, got %q", published)
	}
}

// An answer to a question of a task moved away on another server is refused in
// words for the person, and the page is told to close the question.
func TestRespondToElicitation_SaysTheTaskMoved(t *testing.T) {
	status, body, _ := postElicitationAnswerOf(t, mcpctrl.ErrTaskGone, nil)
	if status != http.StatusGone || !body.Closed || body.Error != mcpctrl.ErrTaskGone.Error() {
		t.Errorf("got %d %+v", status, body)
	}
}

// Before the deadline the agent may be waiting on another instance, so the
// question stays as it is.
func TestRespondToElicitation_LeavesAQuestionBeforeItsDeadline(t *testing.T) {
	for name, closeFunc := range map[string]func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error){
		"not past its deadline": func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
			return &entity.CloseExpiredElicitationResponse{}, nil
		},
		"database unavailable": func(ctx context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
			return nil, errors.New("database unavailable")
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, body, published := postElicitationAnswer(t, closeFunc)
			if status != http.StatusGone {
				t.Fatalf("expected 410, got %d", status)
			}
			if body.Closed || !strings.Contains(body.Error, "has expired") {
				t.Errorf("unexpected error %+v", body)
			}
			if published != nil {
				t.Errorf("expected no event, got %q", published)
			}
		})
	}
}

// A click on a question's card answers it through the same route, its
// content reaching the waiting agent as sent.
func TestRespondToElicitation_ACardsAnswerReachesTheAgent(t *testing.T) {
	userID := monoflake.ID(100).String()
	crudCtrl := &mockCrudElicitation{}
	crudCtrl.checkWorkspaceAccessFunc = func(context.Context, int64, string) (bool, error) { return true, nil }
	srv := &fakeWorkspaceServer{}
	h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: srv}, bus: eventbus.New()}
	trail := captureAudit(t)
	app := fiber.New()
	app.Post("/api/v1/workspaces/:id/tasks/:taskID/elicitation", func(c fiber.Ctx) error {
		signedin.Set(c, userID, userID)
		return h.respondToElicitation()(c)
	})
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/workspaces/"+monoflake.ID(1).String()+"/tasks/"+monoflake.ID(2).String()+"/elicitation",
		bytes.NewBufferString(`{"requestId":"req-1","action":"accept","content":{"name":"release","context":{"branch":"main"},"dataModel":{"notes":"ship it"}}}`))
	t.Cleanup(func() {
		// The answer is the person's own decision: not audited.
		if lines := trail.lines(); len(lines) != 0 {
			t.Errorf("audit lines %v", lines)
		}
		if strings.Contains(trail.buf.String(), "ship it") {
			t.Error("the answer's content was logged")
		}
	})
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("answer = %v, %v", resp, err)
	}
	ctx, _ := srv.elicitContent["context"].(map[string]any)
	model, _ := srv.elicitContent["dataModel"].(map[string]any)
	if srv.elicitAction != "accept" || srv.elicitContent["name"] != "release" || ctx["branch"] != "main" || model["notes"] != "ship it" {
		t.Errorf("the agent got %q %v", srv.elicitAction, srv.elicitContent)
	}
}

// The agent that asked goes on, on its way to another connection: the answer
// waits on the card, and the question is not closed as expired.
func TestRespondToElicitation_HeldForTheAgent(t *testing.T) {
	status, _, _ := postElicitationAnswer(t, func(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		t.Error("closed a question that is still asked")
		return nil, errors.New("closed")
	}, true)
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
}

// A second answer is refused, and the page must not take the question for a
// cancelled one.
func TestRespondToElicitation_AnsweredBefore(t *testing.T) {
	h := &handler{
		crud:       &mockCrudElicitation{},
		mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{elicitErr: mcpctrl.ErrAnsweredBefore}},
	}
	h.crud.(*mockCrudElicitation).checkWorkspaceAccessFunc = func(context.Context, int64, string) (bool, error) { return true, nil }
	app := fiber.New()
	app.Post("/:id/:taskID", func(c fiber.Ctx) error {
		c.Locals("user_id", monoflake.ID(100).String())
		return h.respondToElicitation()(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/"+monoflake.ID(1).String()+"/"+monoflake.ID(2).String(), bytes.NewBufferString(`{"requestId":"req-1","action":"decline"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	var body elicitationError
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusConflict || body.Error != mcpctrl.ErrAnsweredBefore.Error() || body.Closed {
		t.Errorf("%d %+v", resp.StatusCode, body)
	}
}

// A question that still waits, maybe on another server, stays open: the person
// is told so, and nothing says it expired.
func TestRespondToElicitation_NotHeldHere(t *testing.T) {
	h := &handler{
		crud:       &mockCrudElicitation{},
		mcpManager: &fakeMCPManager{server: &fakeWorkspaceServer{elicitErr: errors.New("not found (expired)"), elicitNotHeld: mcpctrl.ErrNotHeld}},
	}
	h.crud.(*mockCrudElicitation).checkWorkspaceAccessFunc = func(context.Context, int64, string) (bool, error) { return true, nil }
	app := fiber.New()
	app.Post("/:id/:taskID", func(c fiber.Ctx) error {
		signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
		return h.respondToElicitation()(c)
	})
	req := httptest.NewRequest(http.MethodPost, "/"+monoflake.ID(1).String()+"/"+monoflake.ID(2).String(), bytes.NewBufferString(`{"requestId":"req-1","action":"decline"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	var body elicitationError
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusConflict || body.Error != mcpctrl.ErrNotHeld.Error() || body.Closed {
		t.Errorf("%d %+v", resp.StatusCode, body)
	}
}

// An answer that could not be checked leaves the question open: it is waited
// on still, and may be answered again.
func TestRespondToElicitation_AnAnswerToGiveAgain(t *testing.T) {
	status, body, published := postElicitationAnswerOf(t, entity.ErrAnswerNotSaved, nil)
	if status != http.StatusConflict || body.Error != entity.ErrAnswerNotSaved.Error() || body.Closed || len(published) != 0 {
		t.Errorf("got %d %+v %q", status, body, published)
	}
}

// A question that could not be closed for want of the database has not expired.
func TestRespondToElicitation_WithNoDatabase(t *testing.T) {
	status, _, _ := postElicitationAnswer(t, func(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		return nil, driver.ErrBadConn
	})
	if status != http.StatusServiceUnavailable {
		t.Errorf("answered %d, want 503", status)
	}
}
