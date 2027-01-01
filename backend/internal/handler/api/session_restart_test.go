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

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type restarts struct {
	agentLauncher
	asked []agentlaunch.RestartRequest
	err   error
}

func (r *restarts) Restart(_ context.Context, rq agentlaunch.RestartRequest) (*entity.CreateSessionResponse, error) {
	r.asked = append(r.asked, rq)
	if r.err != nil {
		return nil, r.err
	}
	return &entity.CreateSessionResponse{Session: entity.SessionView{ID: "new", Status: "starting"}}, nil
}

func TestRestartSession(t *testing.T) {
	l := &restarts{}
	h := &handler{launcher: l}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		signedin.Set(c, "person-1", "user-1")
		return c.Next()
	})
	app.Post(_routePathSessionRestart, h.restartSession())
	post := func(body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/sessions/s1/restart", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}

	for body, want := range map[string]agentlaunch.RestartRequest{
		"":                       {UserID: "user-1", SessionID: "s1"},
		`{"cols":120,"rows":40}`: {UserID: "user-1", SessionID: "s1", Cols: 120, Rows: 40},
	} {
		l.asked = nil
		if code, got := post(body); code != http.StatusAccepted || !strings.Contains(got, `"id":"new"`) || len(l.asked) != 1 || l.asked[0] != want {
			t.Errorf("%q: %d %s, asked %+v", body, code, got, l.asked)
		}
	}
	l.asked = nil
	if code, _ := post("{"); code != http.StatusUnprocessableEntity || len(l.asked) != 0 {
		t.Errorf("a broken body: %d, asked %+v", code, l.asked)
	}
	l.err = entity.NewLaunchError(entity.ErrLaunchBusy, entity.NotRestartable)
	if code, got := post(""); code != http.StatusConflict || !strings.Contains(got, entity.NotRestartable) {
		t.Errorf("a refusal: %d %s", code, got)
	}
}
