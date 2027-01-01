// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func TestFromListPausedWorkResponseEntityToHTTPResponse(t *testing.T) {
	if got, want := string(FromListPausedWorkResponseEntityToHTTPResponse(&entity.ListPausedWorkResponse{})),
		`{"paused":[],"total":0,"agentMade":[],"hooks":[],"slackChannels":[],"leftUserIds":[]}`; got != want {
		t.Errorf("nothing paused: %s", got)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got := string(FromListPausedWorkResponseEntityToHTTPResponse(&entity.ListPausedWorkResponse{
		Paused: []entity.Automation{{ID: 1, Kind: entity.AutomationStep, Title: "s", WorkspaceID: 2, EventID: 3, EventName: "e",
			WorkflowID: 4, WorkflowName: "w", PausedAt: at, MadeBy: entity.PausedTaskPerson{ID: 5, Name: "Bo"}}},
		AgentMade:     []entity.Automation{{ID: 6, Kind: entity.AutomationSchedule, Title: "c", CronSchedule: "0 3 * * *"}},
		Hooks:         []entity.HookAddress{{ID: 7, Name: "h", Enabled: true}},
		SlackChannels: []entity.SlackChannel{{WorkspaceID: 8, Name: "releases"}},
		LeftUserIDs:   []int64{9},
	}))
	id := func(n int64) string { return monoflake.ID(n).String() }
	for _, want := range []string{
		`"paused":[{"id":"` + id(1) + `","kind":"step","title":"s","workspaceId":"` + id(2) + `","eventId":"` + id(3) + `","eventName":"e","workflowId":"` + id(4) + `","workflowName":"w","pausedAt":"2026-01-02T03:04:05Z","madeBy":{`,
		// What runs names no time and nobody.
		`"agentMade":[{"id":"` + id(6) + `","kind":"schedule","title":"c","cronSchedule":"0 3 * * *"}]`,
		`"hooks":[{"id":"` + id(7) + `","name":"h","enabled":true}]`,
		`"slackChannels":[{"workspaceId":"` + id(8) + `","name":"releases"}]`,
		`"leftUserIds":["` + id(9) + `"]`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

func TestFromHTTPRequestToStartPausedWorkRequestEntity(t *testing.T) {
	var got *entity.StartPausedWorkRequest
	app := fiber.New()
	app.Post("/", func(c fiber.Ctx) error {
		got = FromHTTPRequestToStartPausedWorkRequestEntity(c)
		return nil
	})
	send := func(body string) *entity.StartPausedWorkRequest {
		t.Helper()
		res, err := app.Test(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		return got
	}
	one := monoflake.ID(1).String()
	if rq := send(`{"triggerIds":["` + one + `"],"stepIds":["` + one + `"]}`); rq == nil || rq.All ||
		!slices.Equal(rq.TriggerIDs, []int64{1}) || !slices.Equal(rq.StepIDs, []int64{1}) {
		t.Errorf("one of each: %+v", rq)
	}
	if rq := send(`{"all":true}`); rq == nil || !rq.All {
		t.Errorf("all: %+v", rq)
	}
	for _, body := range []string{``, `{}`, `{"all":true,"stepIds":["` + one + `"]}`, `{"triggerIds":["!"]}`} {
		if rq := send(body); rq != nil {
			t.Errorf("%q was taken: %+v", body, rq)
		}
	}
}

func TestFromStartPausedWorkResponseEntityToHTTPResponse(t *testing.T) {
	var out struct{ Started []string }
	if err := json.Unmarshal(FromStartPausedWorkResponseEntityToHTTPResponse(&entity.StartPausedWorkResponse{TriggerIDs: []int64{1}, StepIDs: []int64{2}}), &out); err != nil ||
		!slices.Equal(out.Started, []string{monoflake.ID(1).String(), monoflake.ID(2).String()}) {
		t.Errorf("got %v, %v", out.Started, err)
	}
}
