// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	secretctrl "github.com/agentrq/agentrq/backend/internal/controller/secret"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// fakeSecrets records what reaches the controller and answers with err.
type fakeSecrets struct {
	secretctrl.Controller
	called, name, value, token string
	user, id                   int64
	err                        error
}

var secretAt = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func (f *fakeSecrets) secret() entity.Secret {
	return entity.Secret{ID: 5, Name: "PD_SECRET", UsedBy: []entity.SecretUse{{Kind: entity.SecretUseHookRegistration, ID: 9, Name: "PagerDuty"}},
		CreatedAt: secretAt, UpdatedAt: secretAt}
}

func (f *fakeSecrets) request() entity.SecretRequest {
	return entity.SecretRequest{ID: 3, Name: "PD_SECRET", Message: "for PagerDuty", WorkspaceID: 1, TaskID: 2, ElicitationID: "q1",
		ExpiresAt: secretAt, UsedBy: []entity.SecretUse{}}
}

func (f *fakeSecrets) List(_ context.Context, user int64) ([]entity.Secret, error) {
	f.called, f.user = "List", user
	return []entity.Secret{f.secret()}, f.err
}

func (f *fakeSecrets) Create(_ context.Context, user int64, name, value string) (entity.Secret, error) {
	f.called, f.user, f.name, f.value = "Create", user, name, value
	return f.secret(), f.err
}

func (f *fakeSecrets) Rotate(_ context.Context, user, id int64, value string) (entity.Secret, error) {
	f.called, f.user, f.id, f.value = "Rotate", user, id, value
	return f.secret(), f.err
}

func (f *fakeSecrets) Delete(_ context.Context, user, id int64) error {
	f.called, f.user, f.id = "Delete", user, id
	return f.err
}

func (f *fakeSecrets) Request(_ context.Context, user int64, token string) (entity.SecretRequest, error) {
	f.called, f.user, f.token = "Request", user, token
	return f.request(), f.err
}

func (f *fakeSecrets) Answer(_ context.Context, user int64, token, value string) (entity.SecretRequest, error) {
	f.called, f.user, f.token, f.value = "Answer", user, token, value
	return f.request(), f.err
}

func (f *fakeSecrets) Decline(_ context.Context, user int64, token string) (entity.SecretRequest, error) {
	f.called, f.user, f.token = "Decline", user, token
	return f.request(), f.err
}

func secretApp(s *fakeSecrets, srv *fakeWorkspaceServer, closeFunc func(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error)) (*fiber.App, <-chan []byte) {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", userText)
		return c.Next()
	})
	bus := eventbus.New()
	events := bus.Subscribe(1, userText)
	m := &fakeMCPManager{}
	if srv != nil {
		m.server = srv
	}
	h := &handler{router: app.Group("/api/v1"), secrets: s, mcpManager: m, bus: bus, crud: &mockCrudElicitation{closeFunc: closeFunc}}
	h.registerSecretRoutes()
	return app, events
}

func notClosed(context.Context, entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
	return &entity.CloseExpiredElicitationResponse{}, nil
}

func TestSecretRoutes(t *testing.T) {
	s := &fakeSecrets{}
	app, _ := secretApp(s, &fakeWorkspaceServer{}, notClosed)
	id := monoflake.ID(5).String()
	for _, tc := range []struct {
		method, url, body string
		status            int
		called            string
		want              string
	}{
		{http.MethodGet, "/api/v1/secrets", "", http.StatusOK, "List", `{"secrets":[{"id":"` + id + `","name":"PD_SECRET","usedBy":[{"kind":"hookRegistration","id":"` + regIDText + `","name":"PagerDuty"}]`},
		{http.MethodPost, "/api/v1/secrets", `{"name":"PD_SECRET","value":"v"}`, http.StatusCreated, "Create", `"name":"PD_SECRET"`},
		{http.MethodPut, "/api/v1/secrets/" + id, `{"value":"v2"}`, http.StatusOK, "Rotate", `"id":"` + id + `"`},
		{http.MethodDelete, "/api/v1/secrets/" + id, "", http.StatusNoContent, "Delete", ""},
		{http.MethodGet, "/api/v1/secret-requests/tok", "", http.StatusOK, "Request", `{"name":"PD_SECRET","message":"for PagerDuty","workspaceId":"` + monoflake.ID(1).String() + `","taskId":"` + monoflake.ID(2).String() + `","expiresAt":"2026-12-08T12:00:00Z","exists":false,"usedBy":[]}`},
	} {
		s.called, s.user = "", 0
		status, body := hookRequest(t, app, tc.method, tc.url, []byte(tc.body), jsonHeader)
		if status != tc.status || s.called != tc.called || s.user != 42 || !strings.Contains(body, tc.want) {
			t.Errorf("%s %s = %d %s, called %q as %d", tc.method, tc.url, status, body, s.called, s.user)
		}
		if strings.Contains(body, `"value"`) {
			t.Errorf("%s %s sent a value back: %s", tc.method, tc.url, body)
		}
	}
	if s.id != 5 || s.token != "tok" {
		t.Errorf("reached secret %d, token %q", s.id, s.token)
	}
}

func TestSecretRoutesRefuseBadRequests(t *testing.T) {
	s := &fakeSecrets{}
	app, _ := secretApp(s, nil, notClosed)
	for _, tc := range []struct{ method, url, body string }{
		{http.MethodPost, "/api/v1/secrets", `{`},
		{http.MethodPut, "/api/v1/secrets/0", `{"value":"v"}`},
		{http.MethodPut, "/api/v1/secrets/" + regIDText, `{`},
		{http.MethodPut, "/api/v1/secrets/" + regIDText, `{"name":"RENAME","value":"v"}`},
		{http.MethodDelete, "/api/v1/secrets/0", ""},
		{http.MethodPost, "/api/v1/secret-requests/tok", `{`},
		{http.MethodPost, "/api/v1/secret-requests/tok", `{"name":"OTHER","value":"v"}`},
	} {
		s.called = ""
		if status, _ := hookRequest(t, app, tc.method, tc.url, []byte(tc.body), jsonHeader); status != http.StatusBadRequest || s.called != "" {
			t.Errorf("%s %s %s = %d, called %q", tc.method, tc.url, tc.body, status, s.called)
		}
	}
}

func TestSecretRoutesAnswerTheControllersErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		text   string
	}{
		{entity.ErrNotFound, http.StatusNotFound, "not found"},
		{&entity.SecretError{Kind: entity.SecretConflict, Message: "there is already a secret PD_SECRET"}, http.StatusConflict, "already a secret"},
		{&entity.SecretError{Kind: entity.SecretLimit, Message: "you have 100 secrets"}, http.StatusUnprocessableEntity, "100 secrets"},
		{errors.New("db down"), http.StatusInternalServerError, "internal server error"},
	} {
		s := &fakeSecrets{err: tc.err}
		app, _ := secretApp(s, nil, notClosed)
		for _, r := range []struct{ method, url, body string }{
			{http.MethodGet, "/api/v1/secrets", ""},
			{http.MethodPost, "/api/v1/secrets", `{"name":"A","value":"v"}`},
			{http.MethodPut, "/api/v1/secrets/" + regIDText, `{"value":"v"}`},
			{http.MethodDelete, "/api/v1/secrets/" + regIDText, ""},
			{http.MethodGet, "/api/v1/secret-requests/tok", ""},
			{http.MethodPost, "/api/v1/secret-requests/tok", `{"value":"v"}`},
			{http.MethodPost, "/api/v1/secret-requests/tok/decline", ""},
		} {
			status, body := hookRequest(t, app, r.method, r.url, []byte(r.body), jsonHeader)
			if status != tc.status || !strings.Contains(body, tc.text) {
				t.Errorf("%v: %s %s = %d %s", tc.err, r.method, r.url, status, body)
			}
		}
	}
}

func TestAnsweringASecretRequestTellsTheWaitingAgentOnlyTheName(t *testing.T) {
	s := &fakeSecrets{}
	srv := &fakeWorkspaceServer{}
	app, _ := secretApp(s, srv, notClosed)
	status, body := hookRequest(t, app, http.MethodPost, "/api/v1/secret-requests/tok", []byte(`{"value":"s3cr3t"}`), jsonHeader)
	if status != http.StatusOK || body != `{"name":"PD_SECRET","agentWaiting":true,"workspaceId":"`+monoflake.ID(1).String()+`","taskId":"`+monoflake.ID(2).String()+`"}` {
		t.Fatalf("answer = %d %s", status, body)
	}
	if s.called != "Answer" || s.value != "s3cr3t" || s.token != "tok" {
		t.Errorf("controller got %q %q %q", s.called, s.value, s.token)
	}
	// The question's own name goes back: see RespondToSecretElicitation.
	if srv.secretAnswered != "q1" || srv.elicitAction != "" {
		t.Errorf("the agent was told %q, %q %v", srv.secretAnswered, srv.elicitAction, srv.elicitContent)
	}

	status, body = hookRequest(t, app, http.MethodPost, "/api/v1/secret-requests/tok/decline", nil, nil)
	if status != http.StatusOK || !strings.Contains(body, `"agentWaiting":true`) || srv.elicitAction != "decline" || srv.elicitContent != nil {
		t.Fatalf("decline = %d %s, agent told %q %v", status, body, srv.elicitAction, srv.elicitContent)
	}
}

func TestAnsweringASecretRequestNobodyWaitsForClosesTheQuestion(t *testing.T) {
	var got entity.CloseExpiredElicitationRequest
	closed := func(_ context.Context, req entity.CloseExpiredElicitationRequest) (*entity.CloseExpiredElicitationResponse, error) {
		got = req
		return &entity.CloseExpiredElicitationResponse{Closed: true, Task: entity.Task{ID: 2, WorkspaceID: 1}}, nil
	}
	for name, srv := range map[string]*fakeWorkspaceServer{
		"no server here":      nil,
		"no longer listening": {elicitErr: errors.New("elicitation request not found (expired)")},
	} {
		t.Run(name, func(t *testing.T) {
			app, events := secretApp(&fakeSecrets{}, srv, closed)
			status, body := hookRequest(t, app, http.MethodPost, "/api/v1/secret-requests/tok", []byte(`{"value":"v"}`), jsonHeader)
			if status != http.StatusOK || !strings.Contains(body, `"agentWaiting":false`) {
				t.Fatalf("answer = %d %s", status, body)
			}
			if got.WorkspaceID != 1 || got.TaskID != 2 || got.RequestID != "q1" || got.UserID != userText {
				t.Errorf("closed %+v", got)
			}
			select {
			case ev := <-events:
				if !strings.Contains(string(ev), "task.updated") {
					t.Errorf("published %s", ev)
				}
			default:
				t.Error("the task's page was not told")
			}
		})
	}
	app, events := secretApp(&fakeSecrets{}, nil, notClosed)
	if status, _ := hookRequest(t, app, http.MethodPost, "/api/v1/secret-requests/tok", []byte(`{"value":"v"}`), jsonHeader); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	select {
	case ev := <-events:
		t.Errorf("a question already closed was published: %s", ev)
	default:
	}
}

func TestNoSecretRoutesWithoutAController(t *testing.T) {
	app := fiber.New()
	h := &handler{router: app.Group("/api/v1")}
	h.registerSecretRoutes()
	if status, _ := hookRequest(t, app, http.MethodGet, "/api/v1/secrets", nil, nil); status != http.StatusNotFound {
		t.Fatalf("GET /secrets = %d, want 404", status)
	}
}
