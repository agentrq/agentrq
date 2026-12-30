// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// pausedCrud answers for the account's paused tasks, and notes the start.
type pausedCrud struct {
	crud.Controller
	err     error
	started *entity.StartPausedTasksRequest
	asked   []int64 // the workspaces whose agent was asked for room
}

func (p *pausedCrud) ListPausedTasks(context.Context, entity.ListPausedTasksRequest) (*entity.ListPausedTasksResponse, error) {
	return &entity.ListPausedTasksResponse{Total: 7, Tasks: []entity.PausedTask{{
		Task:   entity.Task{ID: 5, WorkspaceID: 1, Title: "nightly", CronSchedule: "0 9 * * *"},
		MadeBy: entity.PausedTaskPerson{ID: 9, Name: "Bo", Email: "bo@example.com"},
	}}}, p.err
}

func (p *pausedCrud) StartPausedTasks(_ context.Context, rq entity.StartPausedTasksRequest) (*entity.StartPausedTasksResponse, error) {
	p.started = &rq
	task := func(id, workspace int64, status string) entity.Task {
		return entity.Task{ID: id, WorkspaceID: workspace, Status: status, Assignee: "agent"}
	}
	waits := task(4, 3, "notstarted")
	waits.WaitingOn = new(int)
	*waits.WaitingOn = 1
	return &entity.StartPausedTasksResponse{Tasks: []entity.Task{waits, task(5, 1, "cron"), task(6, 2, "notstarted"), task(7, 2, "notstarted"), task(8, 3, "notstarted")}}, p.err
}

// ListTasks says every agent is at work, so none is sent anything.
func (p *pausedCrud) ListTasks(_ context.Context, rq entity.ListTasksRequest) (*entity.ListTasksResponse, error) {
	p.asked = append(p.asked, rq.WorkspaceID)
	return &entity.ListTasksResponse{Tasks: []entity.Task{{ID: 99, Status: "ongoing", Assignee: "agent"}}}, nil
}

func TestPausedWorkIsForTheAccountsAdmins(t *testing.T) {
	const person, account = "0000000000B", "0000000000A"
	says := func(is bool, err error) *addon.Authn {
		return &addon.Authn{Admin: func(context.Context, int64, int64) (bool, error) { return is, err }}
	}
	for name, tc := range map[string]struct {
		person string
		authn  *addon.Authn
		want   int
	}{
		"in their own account":           {person: account, want: http.StatusOK},
		"an admin of it":                 {person: person, authn: says(true, nil), want: http.StatusOK},
		"a member who is none":           {person: person, authn: says(false, nil), want: http.StatusForbidden},
		"nobody says who is":             {person: person, authn: &addon.Authn{}, want: http.StatusForbidden},
		"no add-on":                      {person: person, want: http.StatusForbidden},
		"the add-on cannot tell for now": {person: person, authn: says(true, errors.New("away")), want: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			c := &pausedCrud{}
			h := &handler{crud: c, addOnAuthn: tc.authn, mcpManager: idMCP{&seenIDs{}}}
			for _, rq := range []struct{ method, path, body string }{
				{http.MethodGet, "/paused", ""}, {http.MethodPost, "/paused", `{"all":true}`},
			} {
				status, body := sendPaused(t, h, tc.person, account, rq.method, rq.body)
				if status != tc.want {
					t.Errorf("%s answers %d %s, want %d", rq.method, status, body, tc.want)
				}
			}
			if (c.started != nil) != (tc.want == http.StatusOK) {
				t.Errorf("started %+v", c.started)
			}
		})
	}
}

func sendPaused(t *testing.T, h *handler, person, account, method, body string) (int, string) {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		signedin.Set(c, person, account)
		return c.Next()
	})
	app.Get("/paused", h.listPausedTasks())
	app.Post("/paused", h.startPausedTasks())
	res, err := app.Test(httptest.NewRequest(method, "/paused", strings.NewReader(body)), fiber.TestConfig{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestPausedWorkOverREST(t *testing.T) {
	const account = "0000000000A"
	c := &pausedCrud{}
	h := &handler{crud: c, mcpManager: idMCP{&seenIDs{}}}
	_, body := sendPaused(t, h, account, account, http.MethodGet, "")
	for _, want := range []string{`"total":7`, `"workspaceId":"00000000001"`, `"cronSchedule":"0 9 * * *"`, `"madeBy":{"id":"00000000009","name":"Bo","email":"bo@example.com"}`, `"changedBy":{"id":"","name":"","email":""}`} {
		if !strings.Contains(body, want) {
			t.Errorf("listed %s, want %s in it", body, want)
		}
	}

	status, body := sendPaused(t, h, account, account, http.MethodPost, `{"taskIds":["00000000005","00000000006"]}`)
	if status != http.StatusOK || body != `{"started":["00000000004","00000000005","00000000006","00000000007","00000000008"]}` {
		t.Errorf("started: %d %s", status, body)
	}
	if rq := c.started; rq.All || !slices.Equal(rq.TaskIDs, []int64{5, 6}) || rq.UserID != account || rq.PersonID != account {
		t.Errorf("asked to start %+v", rq)
	}
	// A schedule is offered to nobody, and each agent one task.
	if !slices.Equal(c.asked, []int64{2, 3}) {
		t.Errorf("offered to the agents of %v, want 2 and 3", c.asked)
	}

	tooMany := `{"taskIds":["` + strings.Repeat(`1","`, maxStartPaused) + `1"]}`
	for _, body := range []string{``, `{}`, `{"all":true,"taskIds":["1"]}`, `{"taskIds":["0"]}`, tooMany} {
		if status, _ := sendPaused(t, h, account, account, http.MethodPost, body); status != http.StatusUnprocessableEntity {
			t.Errorf("%.40s answers %d, want 422", body, status)
		}
	}
	c.err = entity.ErrNotFound
	for method, body := range map[string]string{http.MethodGet: "", http.MethodPost: `{"all":true}`} {
		if status, _ := sendPaused(t, h, account, account, method, body); status != http.StatusNotFound {
			t.Errorf("%s, failed, answers %d, want 404", method, status)
		}
	}
}
