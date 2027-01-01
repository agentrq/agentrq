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

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	mcpctrl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// fakeClaude stands for the launcher's switch typed into a Claude Code terminal.
type fakeClaude struct {
	asked []agentlaunch.ClaudeOptionRequest
	err   error
}

func (f *fakeClaude) Restart(context.Context, agentlaunch.RestartRequest) (*entity.CreateSessionResponse, error) {
	return nil, errors.New("no restart here")
}

func (f *fakeClaude) Launch(context.Context, agentlaunch.Request) (*entity.CreateSessionResponse, error) {
	return nil, errors.New("no launch here")
}

func (f *fakeClaude) SignInWays(context.Context, agentlaunch.SignInWaysRequest) (*entity.AgentSignIn, error) {
	return nil, errors.New("no sign-in here")
}

func (f *fakeClaude) SaveAgentKey(context.Context, agentlaunch.SaveAgentKeyRequest) (*entity.AgentSignIn, error) {
	return nil, errors.New("no sign-in here")
}

func (f *fakeClaude) SignIn(context.Context, agentlaunch.SignInRequest) (*entity.CreateSessionResponse, error) {
	return nil, errors.New("no sign-in here")
}

func (f *fakeClaude) SetClaudeOption(_ context.Context, rq agentlaunch.ClaudeOptionRequest) (*entity.SessionView, error) {
	f.asked = append(f.asked, rq)
	return &entity.SessionView{}, f.err
}

// An agent that cannot switch itself may be Claude Code in a terminal, which
// switches when /model or /effort is typed into it. With none running, the
// agent's own refusal stands; a switch Claude Code would not take, or a machine
// that is gone, says so.
func TestAgentSwitchFallsBackToClaudeCodeInATerminal(t *testing.T) {
	user, workspace := monoflake.ID(100).String(), monoflake.ID(1).String()
	for _, sw := range []struct {
		name    string
		route   string
		body    string
		srv     *fakeWorkspaceServer
		handler func(h *handler) fiber.Handler
		refusal error
		want    agentlaunch.ClaudeOptionRequest
		counted entity.Action
	}{
		{"a model", "/agent/model", `{"modelId":"sonnet"}`, &fakeWorkspaceServer{modelErr: mcpctrl.ErrModelSelectUnsupported},
			func(h *handler) fiber.Handler { return h.setAgentModel() }, mcpctrl.ErrModelSelectUnsupported,
			agentlaunch.ClaudeOptionRequest{UserID: user, WorkspaceID: workspace, Model: "sonnet"}, entity.ActionAgentModelSelect},
		{"an effort", "/agent/effort", `{"effort":"max"}`, &fakeWorkspaceServer{effortErr: mcpctrl.ErrEffortSelectUnsupported},
			func(h *handler) fiber.Handler { return h.setAgentEffort() }, mcpctrl.ErrEffortSelectUnsupported,
			agentlaunch.ClaudeOptionRequest{UserID: user, WorkspaceID: workspace, Effort: "max"}, entity.ActionAgentEffortSelect},
	} {
		for _, tc := range []struct {
			name     string
			err      error
			status   int
			wantBody string
		}{
			{"typed into its terminal", nil, http.StatusAccepted, `"requested"`},
			{"no Claude Code running", agentlaunch.ErrNoClaudeTerminal, http.StatusConflict, sw.refusal.Error()},
			{"a switch Claude Code would not take", entity.NewLaunchError(entity.ErrLaunchInvalid, "name one model or one effort Claude Code takes"), http.StatusUnprocessableEntity, "Claude Code takes"},
			{"a machine that is gone", entity.NewLaunchError(entity.ErrLaunchUnreachable, "that machine is not connected"), http.StatusBadGateway, "not connected"},
		} {
			t.Run(sw.name+": "+tc.name, func(t *testing.T) {
				var counted []entity.Action
				crudCtrl := &mockCrudWorkspaceAccess{
					checkWorkspaceAccessFunc: func(context.Context, int64, string) (bool, error) { return true, nil },
					recordTelemetryFunc: func(_ context.Context, rq entity.RecordTelemetryRequest) error {
						counted = append(counted, rq.Action)
						return nil
					},
				}
				claude := &fakeClaude{err: tc.err}
				h := &handler{crud: crudCtrl, mcpManager: &fakeMCPManager{server: sw.srv}, launcher: claude}
				app := fiber.New()
				app.Post("/api/v1/workspaces/:id"+sw.route, func(c fiber.Ctx) error {
					signedin.Set(c, user, user)
					return sw.handler(h)(c)
				})
				req := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+workspace+sw.route, strings.NewReader(sw.body))
				req.Header.Set("Content-Type", "application/json")
				resp, err := app.Test(req)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				if resp.StatusCode != tc.status || !strings.Contains(string(body), tc.wantBody) {
					t.Errorf("status %d, body %s; want %d with %q", resp.StatusCode, body, tc.status, tc.wantBody)
				}
				if len(claude.asked) != 1 || claude.asked[0] != sw.want {
					t.Errorf("asked %+v, want %+v", claude.asked, sw.want)
				}
				if wantCount := tc.err == nil; (len(counted) == 1 && counted[0] == sw.counted) != wantCount {
					t.Errorf("counted %v, want counted %v", counted, wantCount)
				}
			})
		}
	}
}
