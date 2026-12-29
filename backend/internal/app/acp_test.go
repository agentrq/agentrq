// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// fakeACPWorkspaces answers the token check's two questions.
type fakeACPWorkspaces struct {
	noAccess  bool
	accessErr error
	getErr    error
	archived  bool
	asked     []int64 // the workspaces access was checked for
}

func (f *fakeACPWorkspaces) CheckWorkspaceAccess(_ context.Context, workspaceID int64, _ string) (bool, error) {
	f.asked = append(f.asked, workspaceID)
	return !f.noAccess, f.accessErr
}

func (f *fakeACPWorkspaces) GetWorkspace(_ context.Context, req entity.GetWorkspaceRequest) (*entity.GetWorkspaceResponse, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	ws := entity.Workspace{ID: req.ID}
	if f.archived {
		now := time.Now()
		ws.ArchivedAt = &now
	}
	return &entity.GetWorkspaceResponse{Workspace: ws}, nil
}

// fakeACPCounter records what the ACP telemetry hooks were asked to count.
type fakeACPCounter struct{ got []entity.RecordACPV1Request }

func (f *fakeACPCounter) RecordACPV1(_ context.Context, req entity.RecordACPV1Request) {
	f.got = append(f.got, req)
}

func TestACPTokenAuth(t *testing.T) {
	ctx := context.Background()
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	user := monoflake.ID(5).String()
	ws7 := monoflake.ID(7).String()
	mint := func(t *testing.T, fn func() (string, error)) string {
		t.Helper()
		tok, err := fn()
		if err != nil {
			t.Fatalf("minting the token failed: %v", err)
		}
		return tok
	}
	access := func(t *testing.T) string {
		return mint(t, func() (string, error) { return tokens.CreateMCPToken(user, "", ws7, "access") })
	}

	t.Run("a workspace access token resolves to its workspace and user", func(t *testing.T) {
		a := acpTokenAuth{tokens: tokens, workspaces: &fakeACPWorkspaces{}}
		id, got, err := a.resolve(ctx, access(t))
		if err != nil || id != 7 || got != user {
			t.Fatalf("resolve gave (%d, %q, %v), want (7, %q, nil)", id, got, err, user)
		}
	})

	t.Run("a launched agent's token says which session it is", func(t *testing.T) {
		a := acpV1Auth{acpTokenAuth{tokens: tokens, workspaces: &fakeACPWorkspaces{}}}
		launched := mint(t, func() (string, error) { return tokens.CreateLaunchToken(user, ws7, "s9", 0) })
		for tok, want := range map[string]string{launched: "s9", access(t): ""} {
			if member, session, ok := a.Holder(tok); member != "" || session != want || !ok {
				t.Errorf("Holder gave (%q, %q, %v), want session %q", member, session, ok, want)
			}
		}
		if _, _, ok := a.Holder("not a token"); ok {
			t.Error("a token that cannot be read was taken")
		}
	})

	unauthorized := map[string]func() (string, error){
		"a person's session token is unauthorized": func() (string, error) { return tokens.CreateToken(user, user, "a@b.c", "A", "") },
		"a terminal ticket is unauthorized":        func() (string, error) { return tokens.CreateTerminalTicket(user, user, "123") },
		"a refresh token is unauthorized":          func() (string, error) { return tokens.CreateMCPToken(user, "", ws7, "refresh") },
		"an OAuth code is unauthorized":            func() (string, error) { return tokens.CreateOAuthCodeToken(user, "", ws7, "") },
		"the supervisor's token is unauthorized":   func() (string, error) { return tokens.CreateMCPToken(user, "", "coremcp", "access") },
		"a token naming no workspace is unauthorized": func() (string, error) {
			return tokens.CreateMCPToken(user, "", "", "access")
		},
		"a token whose workspace is not an id is unauthorized": func() (string, error) {
			return tokens.CreateMCPToken(user, "", "not-an-id!", "access")
		},
		"a token naming two workspaces is unauthorized": func() (string, error) {
			return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
				Subject: user, Audience: jwt.ClaimStrings{ws7, monoflake.ID(8).String(), "access"},
			}).SignedString([]byte("acp-test-secret"))
		},
		"a token with no user is unauthorized": func() (string, error) { return tokens.CreateMCPToken("", "", ws7, "access") },
		"a token from another secret is unauthorized": func() (string, error) {
			return auth.NewTokenService(auth.TokenConfig{APISecret: "another-secret", MCPSecret: "another-secret"}).CreateMCPToken(user, "", ws7, "access")
		},
	}
	for name, fn := range unauthorized {
		t.Run(name, func(t *testing.T) {
			ws := &fakeACPWorkspaces{}
			a := acpTokenAuth{tokens: tokens, workspaces: ws}
			if _, _, err := a.resolve(ctx, mint(t, fn)); !errors.Is(err, errACPUnauthorized) {
				t.Fatalf("resolve returned %v, want %v", err, errACPUnauthorized)
			}
			if len(ws.asked) != 0 {
				t.Fatalf("workspace access was checked for %v, want no check for a token that is not a workspace's", ws.asked)
			}
		})
	}

	forbidden := map[string]*fakeACPWorkspaces{
		"a token for a workspace the user lost access to is forbidden": {noAccess: true},
		"a workspace that is not there is forbidden":                   {getErr: dataerr.ErrNotFound},
	}
	for name, ws := range forbidden {
		t.Run(name, func(t *testing.T) {
			a := acpTokenAuth{tokens: tokens, workspaces: ws}
			if _, _, err := a.resolve(ctx, access(t)); !errors.Is(err, errACPForbidden) {
				t.Fatalf("resolve returned %v, want %v", err, errACPForbidden)
			}
		})
	}

	unavailable := map[string]*fakeACPWorkspaces{
		"a failed access check refuses nothing":       {accessErr: errors.New("database unavailable")},
		"a workspace that cannot be read, neither is": {getErr: errors.New("database unavailable")},
	}
	for name, ws := range unavailable {
		t.Run(name, func(t *testing.T) {
			a := acpTokenAuth{tokens: tokens, workspaces: ws}
			if _, _, err := a.resolve(ctx, access(t)); !errors.Is(err, errACPUnavailable) {
				t.Fatalf("resolve returned %v, want %v", err, errACPUnavailable)
			}
		})
	}

	t.Run("an archived workspace is reported as archived", func(t *testing.T) {
		a := acpTokenAuth{tokens: tokens, workspaces: &fakeACPWorkspaces{archived: true}}
		if _, _, err := a.resolve(ctx, access(t)); !errors.Is(err, errACPArchived) {
			t.Fatalf("resolve returned %v, want %v", err, errACPArchived)
		}
	})

	t.Run("acpV1Auth maps each failure to acpv1's error", func(t *testing.T) {
		for _, c := range []struct {
			ws    *fakeACPWorkspaces
			token string
			want  error
		}{
			{&fakeACPWorkspaces{}, "not a token", acpv1.ErrUnauthorized},
			{&fakeACPWorkspaces{noAccess: true}, access(t), acpv1.ErrForbidden},
			{&fakeACPWorkspaces{archived: true}, access(t), acpv1.ErrArchived},
			{&fakeACPWorkspaces{accessErr: errors.New("database unavailable")}, access(t), acpv1.ErrUnavailable},
		} {
			if _, _, err := (acpV1Auth{acpTokenAuth{tokens: tokens, workspaces: c.ws}}).WorkspaceForToken(ctx, c.token); !errors.Is(err, c.want) {
				t.Errorf("WorkspaceForToken returned %v, want %v", err, c.want)
			}
		}
		id, got, err := (acpV1Auth{acpTokenAuth{tokens: tokens, workspaces: &fakeACPWorkspaces{}}}).WorkspaceForToken(ctx, access(t))
		if err != nil || id != 7 || got != user {
			t.Errorf("WorkspaceForToken gave (%d, %q, %v), want (7, %q, nil)", id, got, err, user)
		}
	})
}

func TestCountACPV1(t *testing.T) {
	rec := &fakeACPCounter{}
	countACPV1(rec, entity.RecordACPV1Request{})(context.Background(), 70, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{Turn: true})(context.Background(), 71, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{Logout: true})(context.Background(), 72, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{Restore: true})(context.Background(), 73, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{RestoreFail: true})(context.Background(), 74, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{Restart: true})(context.Background(), 75, monoflake.ID(7).String())
	countACPV1(rec, entity.RecordACPV1Request{Streamed: true})(context.Background(), 76, monoflake.ID(7).String())
	want := []entity.RecordACPV1Request{{UserID: 7, WorkspaceID: 70}, {UserID: 7, WorkspaceID: 71, Turn: true}, {UserID: 7, WorkspaceID: 72, Logout: true},
		{UserID: 7, WorkspaceID: 73, Restore: true}, {UserID: 7, WorkspaceID: 74, RestoreFail: true}, {UserID: 7, WorkspaceID: 75, Restart: true},
		{UserID: 7, WorkspaceID: 76, Streamed: true}}
	if !slices.Equal(rec.got, want) {
		t.Fatalf("counted %+v, want %+v", rec.got, want)
	}
}

func TestMountACP(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	token, err := tokens.CreateMCPToken(monoflake.ID(5).String(), "", monoflake.ID(7).String(), "access")
	if err != nil {
		t.Fatalf("minting the token failed: %v", err)
	}
	serve := func(t *testing.T) (*httptest.Server, *acpv1.Hub, *fakeACPCounter) {
		t.Helper()
		hub, counter := acpv1.NewHub(), &fakeACPCounter{}
		mux := http.NewServeMux()
		mountACP(mux, acpDeps{
			hub: hub, counter: counter,
			auth:       acpTokenAuth{tokens: tokens, workspaces: &fakeACPWorkspaces{}},
			workspaces: mcp.NewManager(func(int64, string) *mcp.WorkspaceServer { return &mcp.WorkspaceServer{} }),
			mcpURL:     "https://agentrq.test/mcp/workspace",
			appVersion: "0.10.3",
		})
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return srv, hub, counter
	}
	get := func(t *testing.T, url string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s failed: %v", url, err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	t.Run("the endpoint is mounted on the mux and answers 426 to a plain GET", func(t *testing.T) {
		srv, _, _ := serve(t)
		if code := get(t, srv.URL+"/api/acp/v1"); code != http.StatusUpgradeRequired {
			t.Fatalf("GET /api/acp/v1 answered %d, want 426", code)
		}
	})

	t.Run("only the exact path is mounted", func(t *testing.T) {
		srv, _, _ := serve(t)
		if code := get(t, srv.URL+"/api/acp/v1/x"); code != http.StatusNotFound {
			t.Fatalf("GET /api/acp/v1/x answered %d, want 404", code)
		}
	})

	t.Run("a bridge is opened with initialize and told when the server shuts down", func(t *testing.T) {
		srv, hub, _ := serve(t)
		hdr := http.Header{}
		hdr.Set("Authorization", "Bearer "+token)
		dialer := websocket.Dialer{Subprotocols: []string{"agentrq.bridge.1"}}
		ws, resp, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/acp/v1", hdr)
		if err != nil {
			t.Fatalf("dial failed: %v (%v)", err, resp)
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
		var sawInitialize bool
		for !sawInitialize {
			_, f, err := ws.ReadMessage()
			if err != nil {
				t.Fatalf("the socket failed with %v before initialize", err)
			}
			sawInitialize = strings.Contains(string(f), `"method":"initialize"`) && strings.Contains(string(f), `"version":"0.10.3"`)
		}

		a := &App{server: &stubServer{}, acpV1Hub: hub, cancel: func() {}}
		if err := a.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown returned %v", err)
		}
		for {
			_, _, err := ws.ReadMessage()
			if err == nil {
				continue
			}
			var ce *websocket.CloseError
			if !errors.As(err, &ce) || ce.Code != websocket.CloseGoingAway {
				t.Fatalf("the socket ended with %v, want close 1001", err)
			}
			return
		}
	})
}

// newTestApp builds the whole app the way main does, on a fresh SQLite file.
func newTestApp(t *testing.T, configure ...func(*Config)) *App {
	t.Helper()
	a, err := New(testConfig(t, configure...))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown returned %v", err)
		}
	})
	return a
}

// testConfig is the built-in development config on a fresh database and
// storage folder, changed by configure.
func testConfig(t *testing.T, configure ...func(*Config)) Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ENV", "development")
	t.Setenv("AGENTRQ_AUTH_JWT_SECRET", "acp-test-secret")
	t.Setenv("AGENTRQ_SECRETS_ENCRYPTION_KEY", testTokenKey)
	t.Setenv("AGENTRQ_SQLITE_DSN", filepath.Join(dir, "agentrq.db"))
	t.Setenv("AGENTRQ_STORAGE_DIR", dir)
	t.Chdir("../../cmd/server")
	svc, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	for key, dst := range map[string]any{"app": &cfg.App, "auth": &cfg.Auth, "smtp": &cfg.SMTP, "ssl": &cfg.SSL,
		"slack": &cfg.Slack, "webPush": &cfg.WebPush, "storage": &cfg.Storage, "memory": &cfg.Memory,
		"skills": &cfg.Skills, "pano": &cfg.Pano, "idgen": &cfg.Idgen, "sentry": &cfg.Sentry, "prometheus": &cfg.Prometheus,
		"telemetry": &cfg.Telemetry} {
		if err := svc.Populate(key, dst); err != nil {
			t.Fatalf("config %s: %v", key, err)
		}
	}
	cfg.ConfigSvc = svc
	for _, f := range configure {
		f(&cfg)
	}
	cfg.Web = fstest.MapFS{
		"index.html":    {Data: []byte(`<html><head></head><body><script src="./assets/app.js"></script></body></html>`)},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	return cfg
}

// The real router, Fiber's fallback behind it, always serves the endpoint: a
// bridge with no token is asked for one.
func TestTheAppServesACPV1(t *testing.T) {
	a := newTestApp(t)
	if a.acpV1Hub == nil {
		t.Fatal("the app keeps no ACP v1 hub to close on shutdown")
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/acp/v1", nil)
	rr := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rr, req)
	want := "a workspace access token is required"
	if body := strings.TrimSpace(rr.Body.String()); rr.Code != http.StatusUnauthorized || body != want {
		t.Fatalf("GET /api/acp/v1 answered %d %q, want %d %q", rr.Code, body, http.StatusUnauthorized, want)
	}
}

// downMembers is a member nobody can answer about just now.
type downMembers struct{}

func (downMembers) Check(context.Context, string, string) error { return auth.ErrUnavailable }
func (downMembers) Gone(context.Context, string, string) <-chan struct{} {
	return make(chan struct{})
}

// A new connection is closed for a token that reads as nothing, and not for an
// add-on that failed since the connection was let in.
func TestAMembersNativeConnectionOutlastsAFailingAddOn(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp", Members: downMembers{}})
	token, err := tokens.CreateMCPToken("owner", "member", "space", "access")
	if err != nil {
		t.Fatal(err)
	}
	a := acpV1Auth{acpTokenAuth{tokens: tokens}}
	select {
	case <-a.Gone(context.Background(), token):
		t.Error("closed though nobody said no")
	default:
	}
	select {
	case <-a.Gone(context.Background(), "nothing"):
	default:
		t.Error("open for a token that reads as nothing")
	}
}
