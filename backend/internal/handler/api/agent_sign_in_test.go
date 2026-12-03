// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/daemon/wire"
)

// signInCrud is what the sign-in routes read and count; anything else
// panics through the embedded nil interface.
type signInCrud struct {
	crud.Controller
	machineErr error
	access     bool
	accessErr  error

	created []entity.CreateSessionRequest
	counted []entity.RecordAgentSignInRequest
}

func (c *signInCrud) GetMachine(context.Context, entity.GetMachineRequest) (*entity.GetMachineResponse, error) {
	if c.machineErr != nil {
		return nil, c.machineErr
	}
	return &entity.GetMachineResponse{Machine: entity.MachineView{ID: monoflake.ID(11).String(), Enabled: true}}, nil
}

func (c *signInCrud) GetWorkspace(context.Context, entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	return &entity.GetWorkspaceResponse{Workspace: entity.Workspace{ID: 1, Name: "api", WorkingDirectory: "/srv/app"}}, nil
}

func (c *signInCrud) ActiveSessionForWorkspace(context.Context, entity.ActiveSessionRequest) (*entity.SessionView, error) {
	return nil, nil
}

func (c *signInCrud) CreateSession(_ context.Context, req entity.CreateSessionRequest) (*entity.CreateSessionResponse, error) {
	c.created = append(c.created, req)
	return &entity.CreateSessionResponse{Session: entity.SessionView{ID: monoflake.ID(999).String(), Kind: req.Kind, MachineID: req.MachineID}}, nil
}

func (c *signInCrud) RecordAgentSignIn(_ context.Context, req entity.RecordAgentSignInRequest) {
	c.counted = append(c.counted, req)
}

func (c *signInCrud) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) {
	return c.access, c.accessErr
}

// signInApp serves the sign-in routes for user-1, with machine 11 held by
// conn and saying caps in its hello.
func signInApp(c *signInCrud, conn machinectrl.Conn, mgr *fakeMCPManager, caps ...string) (*fiber.App, *machinectrl.LookupCache) {
	reg := machinectrl.NewRegistry("pod-a")
	if a, ok := conn.(*answeringConn); ok {
		a.reg = reg
	}
	reg.Add(11, conn)
	reg.SetCapabilities(11, conn, caps)
	cache := machinectrl.NewLookupCache(time.Minute)
	h := withLauncher(&handler{crud: c, machineRegistry: reg, acpLookups: cache, mcpManager: mgr})
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		ctx.Locals("user_id", "user-1")
		return ctx.Next()
	})
	app.Get(_routePathAcpAuthMethods, h.listAcpAuthMethods())
	app.Post(_routePathAcpAgentKeys, h.saveAcpAgentKeys())
	app.Post(_routePathAgentSignIn, h.startAgentSignIn())
	app.Post(_routePathAgentSignInAnswer, h.answerAgentSignIn())
	return app, cache
}

var (
	authMethodsURL = "/machines/" + machine11 + "/acp-auth-methods?agent=example-agent"
	agentKeysURL   = "/machines/" + machine11 + "/acp-agent-keys"
	signInURL      = "/workspaces/" + monoflake.ID(1).String() + "/agent/sign-in"
	signInDoneURL  = signInURL + "/answer"
)

func apiKeyMethods() wire.AcpAuthMethodsList {
	return wire.AcpAuthMethodsList{Listed: true, Methods: []wire.AcpAuthMethod{
		{ID: "device", Name: "Sign in with your account", Type: "agent"},
		{ID: "api-key", Name: "API key", Type: "env_var", Vars: []wire.AcpAuthVar{{Name: "EXAMPLE_API_KEY", Secret: true, Set: true}}},
	}}
}

func TestListAcpAuthMethods(t *testing.T) {
	t.Run("answers the machine's list, and keeps it", func(t *testing.T) {
		conn := &answeringConn{replyOp: wire.OpAcpAuthMethods, body: apiKeyMethods()}
		app, _ := signInApp(&signInCrud{}, conn, &fakeMCPManager{}, wire.CapabilityAcpSignIn)

		for range 2 {
			status, body := send(t, app, http.MethodGet, authMethodsURL, "")
			if status != http.StatusOK {
				t.Fatalf("status = %d, body %s", status, body)
			}
			var got wire.AcpAuthMethodsList
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			if got.Agent != "example-agent" || !got.Listed || len(got.Methods) != 2 || !got.Methods[1].Vars[0].Set {
				t.Fatalf("answered %+v, want the machine's list for the agent", got)
			}
		}
		var asked wire.ListAcpAuthMethods
		_ = json.Unmarshal(conn.got.Body, &asked)
		if conn.asks != 1 || conn.got.Op != wire.OpListAcpAuthMethods || asked.Agent != "example-agent" {
			t.Fatalf("asked %d times, last %+v, want one ask for the agent", conn.asks, conn.got)
		}
	})

	t.Run("a machine that could not say answers an empty list and is asked again", func(t *testing.T) {
		conn := &answeringConn{replyOp: wire.OpAcpAuthMethods, body: wire.AcpAuthMethodsList{}}
		app, _ := signInApp(&signInCrud{}, conn, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		for range 2 {
			if status, body := send(t, app, http.MethodGet, authMethodsURL, ""); status != http.StatusOK || body != `{"agent":"example-agent"}` {
				t.Fatalf("answered %d %s, want the agent and nothing listed", status, body)
			}
		}
		if conn.asks != 2 {
			t.Fatalf("asked %d times, want an empty answer not kept", conn.asks)
		}
	})

	t.Run("a machine that does not answer is an empty list", func(t *testing.T) {
		conn := &fakeConn{sendErr: errors.New("socket closed")}
		app, _ := signInApp(&signInCrud{}, conn, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		if status, body := send(t, app, http.MethodGet, authMethodsURL, ""); status != http.StatusOK || body != `{"agent":"example-agent"}` {
			t.Fatalf("answered %d %s, want an empty list", status, body)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		cases := []struct {
			name   string
			url    string
			crud   *signInCrud
			caps   []string
			status int
			says   string
		}{
			{"no agent", "/machines/" + machine11 + "/acp-auth-methods", &signInCrud{}, []string{wire.CapabilityAcpSignIn},
				http.StatusUnprocessableEntity, "invalid request payload"},
			{"not the caller's machine", authMethodsURL, &signInCrud{machineErr: base.ErrNotFound}, []string{wire.CapabilityAcpSignIn},
				http.StatusNotFound, "not found"},
			{"an agentrqd that predates sign-in", authMethodsURL, &signInCrud{}, nil,
				http.StatusConflict, "update agentrqd on this machine to sign an agent in from AgentRQ"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				conn := &answeringConn{replyOp: wire.OpAcpAuthMethods, body: apiKeyMethods()}
				app, _ := signInApp(tc.crud, conn, &fakeMCPManager{}, tc.caps...)
				status, body := send(t, app, http.MethodGet, tc.url, "")
				if status != tc.status || !strings.Contains(body, tc.says) || conn.asks != 0 {
					t.Fatalf("answered %d %s after %d asks, want %d saying %q and no ask", status, body, conn.asks, tc.status, tc.says)
				}
			})
		}
	})
}

func TestSaveAcpAgentKeys(t *testing.T) {
	keys := `{"agent":"example-agent","method":"api-key","values":[{"name":"EXAMPLE_API_KEY","value":"sk-test"}]}`

	t.Run("passes the keys to the machine, forgets what they change, and counts it", func(t *testing.T) {
		conn := &answeringConn{replyOp: wire.OpAcpAgentKeys, body: wire.AcpAgentKeys{Agent: "example-agent"}}
		c := &signInCrud{}
		app, cache := signInApp(c, conn, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		forgotten := []machinectrl.LookupKey{
			{MachineID: 11, Op: wire.OpListAcpAuthMethods, Agent: "example-agent"},
			{MachineID: 11, Op: wire.OpListAcpModels, Agent: "example-agent"},
		}
		for _, key := range forgotten {
			_, _ = cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("old"), true, nil })
		}

		if status, body := send(t, app, http.MethodPost, agentKeysURL, keys); status != http.StatusNoContent {
			t.Fatalf("answered %d %s, want 204", status, body)
		}
		var sent wire.SetAcpAgentKeys
		_ = json.Unmarshal(conn.got.Body, &sent)
		if conn.got.Op != wire.OpSetAcpAgentKeys || sent.Agent != "example-agent" || sent.Method != "api-key" ||
			len(sent.Values) != 1 || sent.Values["EXAMPLE_API_KEY"] != "sk-test" {
			t.Fatalf("sent %+v (%+v), want the keys for the agent's method", conn.got, sent)
		}
		for _, key := range forgotten {
			body, _ := cache.Load(context.Background(), key, func(context.Context) ([]byte, bool, error) { return []byte("new"), false, nil })
			if string(body) != "new" {
				t.Errorf("%s still answered %q after the keys changed", key.Op, body)
			}
		}
		if len(c.counted) != 1 || c.counted[0] != (entity.RecordAgentSignInRequest{UserID: "user-1", MachineID: machine11, KeySaved: true}) {
			t.Fatalf("counted %+v, want one key saved on the machine", c.counted)
		}
	})

	t.Run("the machine's refusal is shown", func(t *testing.T) {
		for refusal, says := range map[string]string{
			`{"error":"example-agent does not read PATH"}`: "example-agent does not read PATH",
			`"not a refusal"`: "the machine did not save the keys",
			`{}`:              "the machine did not save the keys",
		} {
			conn := &answeringConn{replyOp: wire.OpError, body: json.RawMessage(refusal)}
			c := &signInCrud{}
			app, _ := signInApp(c, conn, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
			status, body := send(t, app, http.MethodPost, agentKeysURL, keys)
			if status != http.StatusUnprocessableEntity || !strings.Contains(body, says) || len(c.counted) != 0 {
				t.Fatalf("answered %d %s, counted %v, want 422 saying %q", status, body, c.counted, says)
			}
		}
	})

	t.Run("a machine that does not answer is a bad gateway", func(t *testing.T) {
		app, _ := signInApp(&signInCrud{}, &fakeConn{sendErr: errors.New("socket closed")}, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		if status, body := send(t, app, http.MethodPost, agentKeysURL, keys); status != http.StatusBadGateway || !strings.Contains(body, "could not reach that machine") {
			t.Fatalf("answered %d %s, want 502", status, body)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		cases := []struct {
			name   string
			body   string
			crud   *signInCrud
			caps   []string
			status int
		}{
			{"unreadable", `{`, &signInCrud{}, []string{wire.CapabilityAcpSignIn}, http.StatusUnprocessableEntity},
			{"no agent", `{"method":"api-key","values":[{"name":"A","value":"b"}]}`, &signInCrud{}, []string{wire.CapabilityAcpSignIn}, http.StatusUnprocessableEntity},
			{"no method", `{"agent":"example-agent","values":[{"name":"A","value":"b"}]}`, &signInCrud{}, []string{wire.CapabilityAcpSignIn}, http.StatusUnprocessableEntity},
			{"no values", `{"agent":"example-agent","method":"api-key","values":[]}`, &signInCrud{}, []string{wire.CapabilityAcpSignIn}, http.StatusUnprocessableEntity},
			{"not the caller's machine", keys, &signInCrud{machineErr: base.ErrNotFound}, []string{wire.CapabilityAcpSignIn}, http.StatusNotFound},
			{"an agentrqd that predates sign-in", keys, &signInCrud{}, nil, http.StatusConflict},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				conn := &answeringConn{replyOp: wire.OpAcpAgentKeys, body: wire.AcpAgentKeys{}}
				app, _ := signInApp(tc.crud, conn, &fakeMCPManager{}, tc.caps...)
				if status, body := send(t, app, http.MethodPost, agentKeysURL, tc.body); status != tc.status || conn.asks != 0 {
					t.Fatalf("answered %d %s after %d asks, want %d and no ask", status, body, conn.asks, tc.status)
				}
			})
		}
	})
}

func TestStartAgentSignIn(t *testing.T) {
	t.Run("starts the login in a terminal on the machine", func(t *testing.T) {
		c := &signInCrud{}
		app, _ := signInApp(c, &fakeConn{}, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		status, body := send(t, app, http.MethodPost, signInURL,
			`{"machineId":"`+machine11+`","agent":"example-agent","method":"device","methodType":"agent","cols":100,"rows":30}`)
		if status != http.StatusAccepted {
			t.Fatalf("answered %d %s, want 202", status, body)
		}
		var got entity.CreateSessionResponse
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatal(err)
		}
		if got.Session.ID != monoflake.ID(999).String() || got.Session.Kind != model.SessionKindACPLogin {
			t.Fatalf("answered %+v, want the login session", got)
		}
		if len(c.created) != 1 || c.created[0].Cols != 100 || c.created[0].UserID != "user-1" ||
			len(c.counted) != 1 || c.counted[0].MethodType != "agent" {
			t.Fatalf("created %+v and counted %+v", c.created, c.counted)
		}
	})

	t.Run("refusals are the launcher's", func(t *testing.T) {
		app, _ := signInApp(&signInCrud{}, &fakeConn{}, &fakeMCPManager{}, wire.CapabilityAcpSignIn)
		if status, body := send(t, app, http.MethodPost, signInURL, `{"machineId":"`+machine11+`","agent":"example-agent"}`); status != http.StatusUnprocessableEntity ||
			!strings.Contains(body, "name a workspace, an agent and how it signs in") {
			t.Fatalf("answered %d %s, want the launcher's refusal", status, body)
		}
		if status, _ := send(t, app, http.MethodPost, signInURL, `{`); status != http.StatusUnprocessableEntity {
			t.Fatalf("an unreadable body answered %d, want 422", status)
		}
	})
}

func TestAnswerAgentSignIn(t *testing.T) {
	waiting := &agentlink.SignInRequest{RequestID: "r-1", Message: "Enter code ABCD-1234", URL: "https://auth.example/device"}

	t.Run("answers the sign-in the workspace shows", func(t *testing.T) {
		for _, action := range []string{"accept", "cancel"} {
			srv := &fakeWorkspaceServer{}
			app, _ := signInApp(&signInCrud{access: true}, &fakeConn{}, &fakeMCPManager{server: srv, signIn: waiting})
			if status, body := send(t, app, http.MethodPost, signInDoneURL, `{"requestId":"r-1","action":"`+action+`"}`); status != http.StatusNoContent {
				t.Fatalf("answered %d %s, want 204", status, body)
			}
			if srv.elicitAction != action {
				t.Fatalf("the agent was answered %q, want %q", srv.elicitAction, action)
			}
		}
	})

	t.Run("a sign-in no longer waiting is gone", func(t *testing.T) {
		cases := map[string]*fakeMCPManager{
			"nothing shown":     {server: &fakeWorkspaceServer{}},
			"another one shown": {server: &fakeWorkspaceServer{}, signIn: &agentlink.SignInRequest{RequestID: "r-2"}},
			"no server":         {signIn: waiting},
			"the agent left it": {server: &fakeWorkspaceServer{elicitErr: errors.New("expired")}, signIn: waiting},
		}
		for name, mgr := range cases {
			app, _ := signInApp(&signInCrud{access: true}, &fakeConn{}, mgr)
			if status, body := send(t, app, http.MethodPost, signInDoneURL, `{"requestId":"r-1","action":"accept"}`); status != http.StatusGone ||
				!strings.Contains(body, "no longer waiting") {
				t.Errorf("%s: answered %d %s, want 410", name, status, body)
			}
		}
	})

	t.Run("refusals", func(t *testing.T) {
		mgr := &fakeMCPManager{server: &fakeWorkspaceServer{}, signIn: waiting}
		for name, tc := range map[string]struct {
			crud   *signInCrud
			body   string
			status int
		}{
			"unreadable":       {&signInCrud{access: true}, `{`, http.StatusUnprocessableEntity},
			"no request":       {&signInCrud{access: true}, `{"action":"accept"}`, http.StatusUnprocessableEntity},
			"a decline":        {&signInCrud{access: true}, `{"requestId":"r-1","action":"decline"}`, http.StatusUnprocessableEntity},
			"not the caller's": {&signInCrud{}, `{"requestId":"r-1","action":"accept"}`, http.StatusForbidden},
			"no access check":  {&signInCrud{accessErr: errors.New("database unavailable")}, `{"requestId":"r-1","action":"accept"}`, http.StatusForbidden},
		} {
			app, _ := signInApp(tc.crud, &fakeConn{}, mgr)
			if status, body := send(t, app, http.MethodPost, signInDoneURL, tc.body); status != tc.status {
				t.Errorf("%s: answered %d %s, want %d", name, status, body, tc.status)
			}
		}
		if srv := mgr.server.(*fakeWorkspaceServer); srv.elicitAction != "" {
			t.Fatalf("a refused answer reached the agent: %q", srv.elicitAction)
		}
	})
}

func TestAgentSignInEntity(t *testing.T) {
	if agentSignInEntity(nil) != nil {
		t.Fatal("no sign-in was given an entity")
	}
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	got := agentSignInEntity(&agentlink.SignInRequest{RequestID: "r-1", Message: "m", URL: "https://auth.example", ExpiresAt: at})
	if *got != (entity.AgentSignIn{RequestID: "r-1", Message: "m", URL: "https://auth.example", ExpiresAt: at}) {
		t.Fatalf("entity was %+v", got)
	}
}
