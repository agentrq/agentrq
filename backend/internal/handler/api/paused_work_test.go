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

// automationCrud answers for the account's paused triggers and steps.
type automationCrud struct {
	crud.Controller
	err     error
	shared  []bool
	started *entity.StartPausedWorkRequest
}

func (a *automationCrud) ListPausedWork(_ context.Context, rq entity.ListPausedWorkRequest) (*entity.ListPausedWorkResponse, error) {
	a.shared = append(a.shared, rq.Shared)
	return &entity.ListPausedWorkResponse{
		Paused: []entity.Automation{{ID: 5, Kind: entity.AutomationStep, Title: "s", WorkspaceID: 1, EventID: 2, EventName: "built",
			WorkflowID: 3, WorkflowName: "release", PausedAt: time.Unix(1, 0).UTC(), MadeBy: entity.PausedTaskPerson{ID: 9, Name: "Bo"}}},
		Total:         1,
		AgentMade:     []entity.Automation{{ID: 6, Kind: entity.AutomationSchedule, Title: "n", CronSchedule: "0 9 * * *"}},
		Hooks:         []entity.HookAddress{{ID: 7, Name: "ci", Enabled: true}},
		SlackChannels: []entity.SlackChannel{{WorkspaceID: 1, Name: "ops"}},
	}, a.err
}

func (a *automationCrud) StartPausedWork(_ context.Context, rq entity.StartPausedWorkRequest) (*entity.StartPausedWorkResponse, error) {
	a.started = &rq
	return &entity.StartPausedWorkResponse{TriggerIDs: []int64{5}, StepIDs: []int64{6}}, a.err
}

const automationPerson, automationAccount = "0000000000B", "0000000000A"

func sendWork(t *testing.T, h *handler, person, method, body string) (int, string) {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		signedin.Set(c, person, automationAccount)
		return c.Next()
	})
	app.Get("/work", h.listPausedWork())
	app.Post("/work", h.startPausedWork())
	res, err := app.Test(httptest.NewRequest(method, "/work", strings.NewReader(body)), fiber.TestConfig{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestPausedTriggersAndStepsOverREST(t *testing.T) {
	c := &automationCrud{}
	h := &handler{crud: c}
	_, body := sendWork(t, h, automationAccount, http.MethodGet, "")
	for _, want := range []string{
		`{"paused":[{"id":"00000000005","kind":"step","title":"s","workspaceId":"00000000001","eventId":"00000000002","eventName":"built",`,
		`"workflowId":"00000000003","workflowName":"release","pausedAt":"1970-01-01T00:00:01Z","madeBy":{"id":"00000000009","name":"Bo","email":""},"changedBy":{"id":"","name":"","email":""}}],"total":1,`,
		`"agentMade":[{"id":"00000000006","kind":"schedule","title":"n","cronSchedule":"0 9 * * *"}],`,
		`"hooks":[{"id":"00000000007","name":"ci","enabled":true}],"slackChannels":[{"workspaceId":"00000000001","name":"ops"}],"leftUserIds":[]}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("listed %s, want %s in it", body, want)
		}
	}

	status, body := sendWork(t, h, automationAccount, http.MethodPost, `{"triggerIds":["00000000005"],"stepIds":["00000000006"]}`)
	if status != http.StatusOK || body != `{"started":["00000000005","00000000006"]}` {
		t.Errorf("started: %d %s", status, body)
	}
	if rq := c.started; rq.All || !slices.Equal(rq.TriggerIDs, []int64{5}) || !slices.Equal(rq.StepIDs, []int64{6}) ||
		rq.UserID != automationAccount || rq.PersonID != automationAccount {
		t.Errorf("asked to start %+v", rq)
	}
	if status, _ := sendWork(t, h, automationAccount, http.MethodPost, `{"all":true}`); status != http.StatusOK || !c.started.All {
		t.Errorf("all: %d %+v", status, c.started)
	}

	tooMany := `{"stepIds":["` + strings.Repeat(`1","`, maxStartPaused) + `1"]}`
	for _, body := range []string{``, `{}`, `{"all":true,"stepIds":["1"]}`, `{"triggerIds":["0"]}`, `{"stepIds":["0"]}`, tooMany} {
		if status, _ := sendWork(t, h, automationAccount, http.MethodPost, body); status != http.StatusUnprocessableEntity {
			t.Errorf("%.40s answers %d, want 422", body, status)
		}
	}
	c.err = entity.ErrNotFound
	for method, body := range map[string]string{http.MethodGet: "", http.MethodPost: `{"all":true}`} {
		if status, _ := sendWork(t, h, automationAccount, method, body); status != http.StatusNotFound {
			t.Errorf("%s, failed, answers %d, want 404", method, status)
		}
	}
}

// What an agent made is asked for while several people work in the account.
func TestAnAccountSeveralWorkInIsShared(t *testing.T) {
	says := func(shared bool, err error) *addon.Authn {
		return &addon.Authn{
			Shared: func(context.Context, int64) (bool, error) { return shared, err },
			Admin:  func(context.Context, int64, int64) (bool, error) { return true, nil },
		}
	}
	for name, tc := range map[string]struct {
		person string
		authn  *addon.Authn
		status int
		shared bool
	}{
		"no add-on":                     {person: automationAccount, status: http.StatusOK},
		"the add-on does not say":       {person: automationAccount, authn: &addon.Authn{}, status: http.StatusOK},
		"one person":                    {person: automationAccount, authn: says(false, nil), status: http.StatusOK},
		"several":                       {person: automationAccount, authn: says(true, nil), status: http.StatusOK, shared: true},
		"an admin of another's":         {person: automationPerson, authn: says(false, nil), status: http.StatusOK, shared: true},
		"the add-on cannot say for now": {person: automationAccount, authn: says(false, errors.New("away")), status: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			c := &automationCrud{}
			status, body := sendWork(t, &handler{crud: c, addOnAuthn: tc.authn}, tc.person, http.MethodGet, "")
			if status != tc.status || status == http.StatusOK && !slices.Equal(c.shared, []bool{tc.shared}) {
				t.Errorf("%d %s, asked shared %v", status, body, c.shared)
			}
		})
	}
}
