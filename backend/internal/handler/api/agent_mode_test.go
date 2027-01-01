// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

func TestSetAgentMode(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		access      bool
		noServer    bool
		err         error
		countErr    error
		want        int
		wantBody    string
		wantAsked   bool
		wantCounted bool
		wantAgent   string
	}{
		{name: "a body that is not JSON", body: `not json`, access: true, want: http.StatusBadRequest, wantBody: "invalid request payload"},
		{name: "no mode named", body: `{"mode":"  "}`, access: true, want: http.StatusBadRequest, wantBody: "mode is required"},
		{name: "a caller without access", body: `{"mode":"plan"}`, want: http.StatusForbidden},
		{name: "no server for the workspace", body: `{"mode":"plan"}`, access: true, noServer: true, want: http.StatusNotFound},
		{name: "nothing connected offers modes", body: `{"mode":"plan"}`, access: true, err: mcpctrl.ErrModeSelectUnsupported, want: http.StatusBadRequest,
			wantBody: "does not offer a choice of mode", wantAsked: true},
		{name: "a mode not on offer", body: `{"mode":"yolo"}`, access: true, err: mcpctrl.ErrModeNotOffered, want: http.StatusBadRequest, wantAsked: true},
		{name: "the agent went away", body: `{"mode":"plan"}`, access: true, err: mcpctrl.ErrModeSetNotDelivered, want: http.StatusConflict, wantAsked: true},
		{name: "anything else", body: `{"mode":"plan"}`, access: true, err: errors.New("unexpected mode switch failure"), want: http.StatusInternalServerError,
			wantBody: "failed to select the mode", wantAsked: true},
		{name: "asked and counted", body: `{"mode":"plan","agent":" cursor "}`, access: true, want: http.StatusAccepted, wantBody: `{"requested":"plan"}`, wantAsked: true, wantCounted: true, wantAgent: "cursor"},
		{name: "asked though the count failed", body: `{"mode":"plan"}`, access: true, countErr: errors.New("database unavailable"), want: http.StatusAccepted, wantAsked: true, wantCounted: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var counted []entity.Action
			crudCtrl := &mockCrudWorkspaceAccess{
				checkWorkspaceAccessFunc: func(ctx context.Context, id int64, userID string) (bool, error) { return tc.access, nil },
				recordTelemetryFunc: func(ctx context.Context, rq entity.RecordTelemetryRequest) error {
					counted = append(counted, rq.Action)
					return tc.countErr
				},
			}
			srv := &fakeWorkspaceServer{modeErr: tc.err}
			mgr := &fakeMCPManager{server: srv}
			if tc.noServer {
				mgr.server = nil
			}
			h := &handler{crud: crudCtrl, mcpManager: mgr}
			app := fiber.New()
			app.Post("/api/v1/workspaces/:id/agent/mode", func(c fiber.Ctx) error {
				signedin.Set(c, monoflake.ID(100).String(), monoflake.ID(100).String())
				return h.setAgentMode()(c)
			})

			req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+monoflake.ID(1).String()+"/agent/mode", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.want || !strings.Contains(string(body), tc.wantBody) {
				t.Fatalf("got %d %s, want %d containing %q", resp.StatusCode, body, tc.want, tc.wantBody)
			}
			if asked := srv.modeCalls == 1; asked != tc.wantAsked {
				t.Fatalf("asked the agent %d times, want asked=%v", srv.modeCalls, tc.wantAsked)
			}
			if tc.wantAsked && !strings.Contains(tc.body, `"`+srv.mode+`"`) {
				t.Fatalf("asked for %q", srv.mode)
			}
			if srv.switchAgent != tc.wantAgent {
				t.Fatalf("switched agent %q, want %q", srv.switchAgent, tc.wantAgent)
			}
			if got := len(counted) == 1 && counted[0] == entity.ActionAgentModeSelect; got != tc.wantCounted {
				t.Fatalf("counted %v, want counted=%v", counted, tc.wantCounted)
			}
		})
	}
}

func TestAgentModeEntity(t *testing.T) {
	if agentModeEntity(nil) != nil {
		t.Fatal("a nil snapshot did not stay nil")
	}
	got := agentModeEntity(&agentlink.ModeSnapshot{SessionID: "s1", CurrentMode: "agent",
		Modes: []agentlink.Mode{{ID: "agent", Name: "Agent", Description: "Full agent capabilities"}, {ID: "plan", Name: "Plan"}}})
	if got.CurrentMode != "agent" || len(got.Modes) != 2 ||
		got.Modes[0] != (entity.AgentModeOption{ID: "agent", Name: "Agent", Description: "Full agent capabilities"}) {
		t.Fatalf("got %+v", got)
	}
	states := agentClientEntities([]agentlink.AgentState{{ClientInfo: agentlink.ClientInfo{Agent: "cursor", Name: "cursor"},
		Mode: &agentlink.ModeSnapshot{CurrentMode: "plan", Modes: []agentlink.Mode{{ID: "plan", Name: "Plan"}}}}})
	if len(states) != 1 || states[0].Mode == nil || states[0].Mode.CurrentMode != "plan" {
		t.Fatalf("the agent's modes were not carried: %+v", states)
	}
}
