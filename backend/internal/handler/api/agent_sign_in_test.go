// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

// fakeSignIn answers the sign-in calls and keeps what it was asked.
type fakeSignIn struct {
	fakeClaude
	ways    *entity.AgentSignIn
	session *entity.CreateSessionResponse
	err     error

	listed  []agentlaunch.SignInWaysRequest
	saved   []agentlaunch.SaveAgentKeyRequest
	started []agentlaunch.SignInRequest
}

func (f *fakeSignIn) Restart(context.Context, agentlaunch.RestartRequest) (*entity.CreateSessionResponse, error) {
	return nil, nil
}

func (f *fakeSignIn) SignInWays(_ context.Context, rq agentlaunch.SignInWaysRequest) (*entity.AgentSignIn, error) {
	f.listed = append(f.listed, rq)
	return f.ways, f.err
}

func (f *fakeSignIn) SaveAgentKey(_ context.Context, rq agentlaunch.SaveAgentKeyRequest) (*entity.AgentSignIn, error) {
	f.saved = append(f.saved, rq)
	return f.ways, f.err
}

func (f *fakeSignIn) SignIn(_ context.Context, rq agentlaunch.SignInRequest) (*entity.CreateSessionResponse, error) {
	f.started = append(f.started, rq)
	return f.session, f.err
}

func signInApp(f *fakeSignIn, cache *machinectrl.LookupCache) *fiber.App {
	h := &handler{launcher: f, acpLookups: cache}
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		signedin.Set(ctx, "person", "user-1")
		return ctx.Next()
	})
	h.router = app
	h.registerAgentSignInRoutes()
	return app
}

var signInMachine11 = monoflake.ID(11).String()

func TestListAgentSignInAnswersTheWays(t *testing.T) {
	f := &fakeSignIn{ways: &entity.AgentSignIn{Agent: "antigravity-acp", Ways: []entity.AgentSignInWay{{ID: "terminal-login", Kind: "link", Name: "Google account"}}}}
	app := signInApp(f, nil)
	status, body := callCustomAgents(t, app, http.MethodGet, "/machines/"+signInMachine11+"/agent-sign-in?agent=antigravity-acp", "")
	if status != http.StatusOK || body != `{"agent":"antigravity-acp","ways":[{"id":"terminal-login","kind":"link","name":"Google account","saved":false}]}` {
		t.Errorf("%d %s", status, body)
	}
	if len(f.listed) != 1 || f.listed[0] != (agentlaunch.SignInWaysRequest{UserID: "user-1", MachineID: signInMachine11, Agent: "antigravity-acp"}) {
		t.Errorf("asked %+v", f.listed)
	}

	f.err = entity.NewLaunchError(entity.ErrLaunchBusy, "studio is offline. Start agentrqd there, then sign in.")
	status, body = callCustomAgents(t, app, http.MethodGet, "/machines/"+signInMachine11+"/agent-sign-in?agent=antigravity-acp", "")
	if status != http.StatusConflict || body != `{"error":{"message":"studio is offline. Start agentrqd there, then sign in.","code":409}}` {
		t.Errorf("refusal = %d %s", status, body)
	}
}

// A saved key reaches the controller and makes the agent's models be asked
// again; a refused one forgets nothing.
func TestSaveAgentKeyForgetsTheModels(t *testing.T) {
	cache := machinectrl.NewLookupCache(time.Hour)
	models := machinectrl.LookupKey{MachineID: 11, Op: wire.OpListAcpModels, Agent: "codex-acp"}
	fill := func() {
		_, _ = cache.Load(context.Background(), models, func(context.Context) ([]byte, bool, error) { return []byte(`{"models":[1]}`), true, nil })
	}
	cached := func() bool {
		hit := true
		_, _ = cache.Load(context.Background(), models, func(context.Context) ([]byte, bool, error) { hit = false; return nil, false, nil })
		return hit
	}
	f := &fakeSignIn{err: entity.NewLaunchError(entity.ErrLaunchInvalid, "studio refused: no")}
	app := signInApp(f, cache)
	path := "/machines/" + signInMachine11 + "/agent-sign-in/key"
	fill()
	if status, _ := callCustomAgents(t, app, http.MethodPut, path, `{"agent":"codex-acp","way":"api-key","key":"a b"}`); status != http.StatusUnprocessableEntity || !cached() {
		t.Errorf("refused: %d, cached %v", status, cached())
	}

	f.err = nil
	f.ways = &entity.AgentSignIn{Agent: "codex-acp", Ways: []entity.AgentSignInWay{{ID: "api-key", Kind: "key", Saved: true}}}
	status, body := callCustomAgents(t, app, http.MethodPut, path, `{"agent":"codex-acp","way":"api-key","key":"sk-1"}`)
	if status != http.StatusOK || body != `{"agent":"codex-acp","ways":[{"id":"api-key","kind":"key","name":"","saved":true}]}` {
		t.Errorf("saved = %d %s", status, body)
	}
	if cached() {
		t.Error("the models were still cached")
	}
	if last := f.saved[len(f.saved)-1]; last != (agentlaunch.SaveAgentKeyRequest{UserID: "user-1", MachineID: signInMachine11, Agent: "codex-acp", Way: "api-key", Key: "sk-1"}) {
		t.Errorf("saved %+v", last)
	}
	if status, _ := callCustomAgents(t, app, http.MethodPut, path, `[`); status != http.StatusUnprocessableEntity || len(f.saved) != 2 {
		t.Errorf("unreadable = %d", status)
	}
}

func TestStartAgentSignInAnswersTheSession(t *testing.T) {
	f := &fakeSignIn{session: &entity.CreateSessionResponse{Session: entity.SessionView{ID: "s1", Kind: "acp-login"}}}
	app := signInApp(f, nil)
	path := "/workspaces/" + monoflake.ID(1).String() + "/agent/sign-in"
	status, body := callCustomAgents(t, app, http.MethodPost, path,
		`{"machineId":"`+signInMachine11+`","agent":"antigravity-acp","way":"terminal-login","allowUnverified":true,"cols":200,"rows":40}`)
	if status != http.StatusAccepted || len(f.started) != 1 {
		t.Fatalf("%d %s", status, body)
	}
	want := agentlaunch.SignInRequest{UserID: "user-1", WorkspaceID: monoflake.ID(1).String(), MachineID: signInMachine11, Agent: "antigravity-acp",
		Way: "terminal-login", AllowUnverified: true, Cols: 200, Rows: 40}
	if f.started[0] != want {
		t.Errorf("started %+v", f.started[0])
	}

	f.err = entity.NewLaunchError(entity.ErrLaunchUnreachable, "could not reach that machine")
	if status, _ := callCustomAgents(t, app, http.MethodPost, path, `{"agent":"a","way":"w"}`); status != http.StatusBadGateway {
		t.Errorf("unreachable = %d", status)
	}
	if status, _ := callCustomAgents(t, app, http.MethodPost, path, `[`); status != http.StatusUnprocessableEntity {
		t.Errorf("unreadable = %d", status)
	}
}
