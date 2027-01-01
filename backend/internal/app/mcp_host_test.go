// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// mcpHostGet sends a GET for url to a's server, with extra headers.
func mcpHostGet(a *App, url string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	return rec
}

// mcpHostApp is a server at https://agentrq.example.com with mcp.host set,
// one workspace, and tokens for it and for the supervisor.
func mcpHostApp(t *testing.T, mcpHost string) (a *App, workspace int64, wsToken, supervisor, session string) {
	t.Helper()
	a = newTestApp(t, func(cfg *Config) {
		cfg.App.Domain = "example.com"
		cfg.App.BaseURL = "https://agentrq.example.com"
		cfg.MCP.Host = mcpHost
	}, keepingAccounts(t), signingIn(t))
	repo := testRepo(a)
	ctx := context.Background()
	const user, ws = int64(4_320_001), int64(4_320_002)
	if _, err := repo.CreateUser(ctx, model.User{ID: user, Email: "onehost@example.com", Name: "One host"}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, model.Workspace{ID: ws, UserID: user, Name: "One host"}); err != nil {
		t.Fatal(err)
	}
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
	userID := monoflake.ID(user).String()
	var err error
	if wsToken, err = tokens.CreateMCPToken(userID, "", monoflake.ID(ws).String(), "access"); err != nil {
		t.Fatal(err)
	}
	if supervisor, err = tokens.CreateSupervisorToken(userID, "", auth.SupervisorResource, "access"); err != nil {
		t.Fatal(err)
	}
	return a, ws, wsToken, supervisor, newTestToken(t, tokens, userID)
}

const mcpHostInitialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`

// mcpHostOpen initializes MCP at url, and fails the test unless it answers:
// with a session, which the workspace server opens and the stateless
// supervisor doesn't.
func mcpHostOpen(t *testing.T, a *App, url, token string, stateful bool) string {
	t.Helper()
	status, session, body := staticMCPPost(a, url, token, "", mcpHostInitialize)
	if status != http.StatusOK || !strings.Contains(body, `"protocolVersion"`) || stateful != (session != "") {
		t.Fatalf("%s: initialize = %d, session %q: %s", url, status, session, body)
	}
	if !stateful {
		return ""
	}
	if status, _, body := staticMCPPost(a, url, token, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("%s: initialized = %d: %s", url, status, body)
	}
	return session
}

// mcpHostJSON decodes a JSON answer, failing the test unless it is a 200.
func mcpHostJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var doc map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("= %d %s", rec.Code, rec.Body)
	}
	return doc
}

// With mcp.host the web app's own host, the one host serves the web app and
// both MCP servers, by path, and hands that URL out everywhere.
func TestMCPHostIsTheWebAppsHost(t *testing.T) {
	a, ws, wsToken, supervisor, session := mcpHostApp(t, "agentrq.example.com")
	const app = "https://agentrq.example.com"

	// Both servers answer by path, each to its own token.
	mcpHostOpen(t, a, app+"/mcp/workspace", wsToken, true)
	coreSession := mcpHostOpen(t, a, app+"/mcp", supervisor, false)

	// The supervisor hands out the workspace URL on the same host.
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workspace","arguments":{"action":"get","payload":{"id":%q}}}}`, monoflake.ID(ws).String())
	if _, _, body := staticMCPPost(a, app+"/mcp", supervisor, coreSession, call); !strings.Contains(body, app+"/mcp/workspace") {
		t.Errorf("workspace get = %s", body)
	}
	// So does the REST API, which the web app's connect instructions show.
	req := httptest.NewRequest(http.MethodGet, app+"/api/v1/workspaces/"+monoflake.ID(ws).String(), nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: session})
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"`+app+`/mcp/workspace"`) {
		t.Errorf("GET workspace = %d %s", rec.Code, rec.Body)
	}
	// And the manifest.
	if body := mcpHostGet(a, app+"/.well-known/mcp.json").Body.String(); !strings.Contains(body, app+"/mcp") || strings.Contains(body, "mcp.example.com") {
		t.Errorf("manifest = %s", body)
	}

	// OAuth discovery on the app host, with the endpoints under /mcp.
	https := []string{"X-Forwarded-Proto", "https"}
	for path, want := range map[string]string{
		"/.well-known/oauth-protected-resource/mcp":           app + "/mcp",
		"/.well-known/oauth-protected-resource/mcp/workspace": app + "/mcp/workspace",
	} {
		if doc := mcpHostJSON(t, mcpHostGet(a, app+path, https...)); doc["resource"] != want {
			t.Errorf("%s: resource = %v, want %s", path, doc["resource"], want)
		}
	}
	for path, want := range map[string]string{
		"/.well-known/oauth-authorization-server":               app + "/mcp/oauth2/authorize",
		"/.well-known/oauth-authorization-server/mcp/workspace": app + "/mcp/workspace/oauth2/authorize",
	} {
		if doc := mcpHostJSON(t, mcpHostGet(a, app+path, https...)); doc["authorization_endpoint"] != want {
			t.Errorf("%s: authorization_endpoint = %v, want %s", path, doc["authorization_endpoint"], want)
		}
	}
	// An unsigned client is pointed at that metadata.
	if status, _, _ := staticMCPPost(a, app+"/mcp/workspace", "", "", mcpHostInitialize); status != http.StatusUnauthorized {
		t.Errorf("no token = %d, want 401", status)
	}

	// Every other page is still the web app.
	for _, path := range []string{"/", "/workspaces", "/settings/account"} {
		if rec := mcpHostGet(a, app+path, "Accept", "text/html"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
			t.Errorf("%s = %d %s, want the web app", path, rec.Code, rec.Body)
		}
	}

	// The default hosts are no longer this server's, and old workspace hosts
	// are like any other host: no 410.
	for _, url := range []string{"https://mcp.example.com/mcp", "https://app.example.com/", "https://1.mcp.example.com/"} {
		if rec := mcpHostGet(a, url); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", url, rec.Code, rec.Body)
		}
	}
}

// With mcp.host a host of its own, that host answers MCP at every path, with
// its OAuth endpoints at the root, and the web app's host is BaseURL's.
func TestMCPHostIsAHostOfItsOwn(t *testing.T) {
	a, ws, wsToken, supervisor, _ := mcpHostApp(t, "agents.example.com")
	const mcp, app = "https://agents.example.com", "https://agentrq.example.com"

	mcpHostOpen(t, a, mcp+"/mcp/workspace", wsToken, true)
	coreSession := mcpHostOpen(t, a, mcp+"/mcp", supervisor, false)
	mcpHostOpen(t, a, mcp+"/", supervisor, false)
	call := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"workspace","arguments":{"action":"get","payload":{"id":%q}}}}`, monoflake.ID(ws).String())
	if _, _, body := staticMCPPost(a, mcp+"/mcp", supervisor, coreSession, call); !strings.Contains(body, mcp+"/mcp/workspace") {
		t.Errorf("workspace get = %s", body)
	}

	doc := mcpHostJSON(t, mcpHostGet(a, mcp+"/.well-known/oauth-authorization-server", "X-Forwarded-Proto", "https"))
	if doc["authorization_endpoint"] != mcp+"/oauth2/authorize" {
		t.Errorf("authorization_endpoint = %v, want it at the root", doc["authorization_endpoint"])
	}
	if rec := mcpHostGet(a, app+"/", "Accept", "text/html"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html") {
		t.Errorf("the web app = %d %s", rec.Code, rec.Body)
	}
	// Every path on the MCP host is MCP's, the public add-on routes' too, so
	// their bounds are not: MCP takes a larger body than they do.
	padded := strings.Repeat(" ", 1<<20) + call
	want, _, _ := staticMCPPost(a, mcp+"/mcp", supervisor, coreSession, padded)
	if code, _, body := staticMCPPost(a, mcp+"/api/v1/public/addons/x", supervisor, coreSession, padded); want != http.StatusOK || code != want {
		t.Errorf("a large call at a public route's path = %d %.200s, at /mcp %d", code, body, want)
	}
	// The mux matches the host as it is written: any other writing of it
	// reaches the public routes, and is bounded as they are.
	for _, url := range []string{app, "https://AGENTS.example.com"} {
		if code, _, body := staticMCPPost(a, url+"/api/v1/public/addons/x", "", "", padded); code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s = %d %.200s, want 413", url, code, body)
		}
	}
	for _, url := range []string{"https://mcp.example.com/mcp", "https://app.example.com/", "https://1.mcp.example.com/"} {
		if rec := mcpHostGet(a, url); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404", url, rec.Code, rec.Body)
		}
	}
}

// AGENTRQ_MCP_HOST reaches mcp.host, in lowercase, and a server that can't
// serve it refuses to start, naming it.
func TestCheckConfigMCPHost(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_DOMAIN", "example.com")
	t.Setenv("AGENTRQ_BASE_URL", "https://agentrq.example.com")
	t.Setenv("AGENTRQ_MCP_HOST", "AgentRQ.example.com")
	base := bundledConfig(t)
	if err := checkConfig(base); err != nil {
		t.Fatalf("the web app's host: %v", err)
	}
	cfg, err := LoadConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := newDeployment(cfg).CoreMCPURL(), "https://agentrq.example.com/mcp"; got != want {
		t.Errorf("CoreMCPURL = %q, want %q", got, want)
	}
	for _, tc := range []struct{ key, block, want string }{
		{"mcp", `{"host":"agents.example.com"}`, ""},
		{"mcp", `{"host":"https://agentrq.example.com"}`, `mcp.host: "https://agentrq.example.com" is not a host name`},
		{"mcp", `{"host":"agents.example.org"}`, `mcp.host: "agents.example.org" and app.baseUrl "https://agentrq.example.com" must both be under app.domain`},
		{"app", `{"basePath":"/agentrq","baseUrl":"https://agentrq.example.com/agentrq"}`, `mcp.host: "agentrq.example.com" with app.basePath "/agentrq"`},
		{"app", `{"baseUrl":"https://other.example.com"}`, ""},
	} {
		svc, err := config.Overlay(base, map[string][]byte{tc.key: []byte(tc.block)})
		if err != nil {
			t.Fatal(err)
		}
		err = checkConfig(svc)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s %s: %v, want %q", tc.key, tc.block, err, tc.want)
		}
	}
	t.Setenv("AGENTRQ_REGION", "us")
	if err := checkConfig(bundledConfig(t)); err == nil || !strings.Contains(err.Error(), `mcp.host: "agentrq.example.com" with region "us" can't be set in a region`) {
		t.Errorf("in a region: %v", err)
	}
}

// AGENTRQ_MCP_HOST is read at every start, never stored: a server that ran
// without it takes it once it is set, as the proxy in front hands it over,
// and an admin's save is checked against the env's.
func TestMCPHostFollowsTheEnvAfterTheFirstStart(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SQLITE_DSN", t.TempDir()+"/agentrq.db")
	t.Setenv("AGENTRQ_DOMAIN", "example.com")
	t.Setenv("AGENTRQ_BASE_URL", "https://agentrq.example.com")
	load := func(want string) Config {
		t.Helper()
		cfg, err := Load(bundledConfig(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := newDeployment(cfg).CoreMCPURL(); got != want {
			t.Fatalf("CoreMCPURL = %q, want %q", got, want)
		}
		return cfg
	}
	load("https://mcp.example.com/mcp").DB.Close(context.Background())

	t.Setenv("AGENTRQ_MCP_HOST", "agentrq.example.com")
	cfg := load("https://agentrq.example.com/mcp")
	_, err := cfg.AppConfig.Update(context.Background(), entity.UpdateAppConfigurationRequest{
		Reason: "why",
		Key:    "app", Value: json.RawMessage(`{"basePath":"/agentrq","baseUrl":"https://agentrq.example.com/agentrq","domain":"example.com"}`),
	})
	var refused *entity.AppConfigurationError
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, `mcp.host: "agentrq.example.com" with app.basePath "/agentrq"`) {
		t.Fatalf("a base path beside the env's mcp.host: %v", err)
	}
	cfg.DB.Close(context.Background())

	t.Setenv("AGENTRQ_MCP_HOST", "")
	load("https://mcp.example.com/mcp").DB.Close(context.Background())
}

// On one host, over a real listener, an MCP client finds the sign-in from the
// URL it was given alone, every endpoint the metadata names answers as OAuth,
// and the web app's catch-all takes none of them, nor MCP an app page.
func TestMCPHostOAuthOnTheWebAppsHostOverTheWire(t *testing.T) {
	a, _, _, _, session := mcpHostApp(t, "agentrq.example.com")
	srv := httptest.NewServer(a.server.(http.Handler))
	t.Cleanup(srv.Close)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	const app = "https://agentrq.example.com"
	// send is a request for an https://agentrq.example.com URL, sent to srv
	// as the proxy in front would: Host kept, the scheme in a header.
	plain := false
	send := func(method, url, contentType, body string, cookie bool) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+strings.TrimPrefix(url, app), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "agentrq.example.com"
		if !plain {
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if cookie {
			req.AddCookie(&http.Cookie{Name: "at", Value: session})
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b strings.Builder
		if _, err := io.Copy(&b, res.Body); err != nil {
			t.Fatal(err)
		}
		return res, b.String()
	}
	getJSON := func(url string) map[string]any {
		t.Helper()
		res, body := send(http.MethodGet, url, "", "", false)
		var doc map[string]any
		if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &doc) != nil {
			t.Fatalf("GET %s = %d %s", url, res.StatusCode, body)
		}
		return doc
	}
	spa := func(body string) bool { return strings.Contains(body, "<html") && !strings.Contains(body, "oauth") }

	for _, server := range []string{app + "/mcp", app + "/mcp/workspace"} {
		// No token: a 401 pointing at the server's own resource metadata.
		res, body := send(http.MethodPost, server, "application/json", mcpHostInitialize, false)
		challenge := res.Header.Get("WWW-Authenticate")
		prm := app + "/.well-known/oauth-protected-resource" + strings.TrimPrefix(server, app)
		if res.StatusCode != http.StatusUnauthorized || !strings.Contains(challenge, `resource_metadata="`+prm+`"`) {
			t.Fatalf("%s without a token = %d %q %s", server, res.StatusCode, challenge, body)
		}
		doc := getJSON(prm)
		issuers, _ := doc["authorization_servers"].([]any)
		if doc["resource"] != server || len(issuers) != 1 {
			t.Fatalf("%s: protected resource = %v", server, doc)
		}
		// RFC 8414: the issuer's path goes after the well-known name.
		issuer, _ := issuers[0].(string)
		meta := getJSON(app + "/.well-known/oauth-authorization-server" + strings.TrimPrefix(issuer, app))
		if meta["issuer"] != issuer {
			t.Fatalf("%s: metadata = %v", server, meta)
		}
		for _, k := range []string{"authorization_endpoint", "token_endpoint", "registration_endpoint"} {
			if u, _ := meta[k].(string); !strings.HasPrefix(u, server+"/oauth2/") {
				t.Errorf("%s: %s = %v, want it under %s/oauth2/", server, k, meta[k], server)
			}
		}

		// Registration, as a client does first.
		res, body = send(http.MethodPost, meta["registration_endpoint"].(string), "application/json", `{"client_name":"t","redirect_uris":["http://127.0.0.1:9/cb"],"token_endpoint_auth_method":"none"}`, false)
		var reg map[string]any
		if res.StatusCode != http.StatusCreated || json.Unmarshal([]byte(body), &reg) != nil || reg["client_id"] == "" {
			t.Fatalf("%s: register = %d %s", server, res.StatusCode, body)
		}
		// The authorize endpoint: signed out, it sends the person to sign in;
		// signed in, it is the consent page, never the web app.
		authorize := fmt.Sprintf("%s?response_type=code&client_id=%s&redirect_uri=%s&code_challenge=%s&code_challenge_method=S256&state=s&resource=%s",
			meta["authorization_endpoint"], reg["client_id"], "http%3A%2F%2F127.0.0.1%3A9%2Fcb", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", server)
		if res, body := send(http.MethodGet, authorize, "", "", false); res.StatusCode != http.StatusFound || spa(body) {
			t.Errorf("%s: authorize signed out = %d %s", server, res.StatusCode, body)
		}
		if res, body := send(http.MethodGet, authorize, "", "", true); res.StatusCode != http.StatusOK || !strings.Contains(body, "consent") {
			t.Errorf("%s: authorize signed in = %d %.300s", server, res.StatusCode, body)
		}
		// The token endpoint refuses a code it never issued, as OAuth.
		res, body = send(http.MethodPost, meta["token_endpoint"].(string), "application/x-www-form-urlencoded", "grant_type=authorization_code&code=x&redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb&code_verifier=v&client_id="+reg["client_id"].(string), false)
		if res.StatusCode != http.StatusUnauthorized || !strings.Contains(body, `"invalid_grant"`) {
			t.Errorf("%s: token = %d %s", server, res.StatusCode, body)
		}
	}

	// A proxy that says nothing of the scheme still gets https URLs: the
	// one host is the deployment's, and BaseURL is https.
	plain = true
	if doc := getJSON(app + "/.well-known/oauth-protected-resource/mcp/workspace"); doc["resource"] != app+"/mcp/workspace" {
		t.Errorf("without X-Forwarded-Proto: resource = %v", doc["resource"])
	}
	if doc := getJSON(app + "/.well-known/oauth-authorization-server"); doc["token_endpoint"] != app+"/mcp/oauth2/token" {
		t.Errorf("without X-Forwarded-Proto: token_endpoint = %v", doc["token_endpoint"])
	}
	plain = false

	// App pages are the web app, with no MCP challenge.
	for _, path := range []string{"/", "/workspaces", "/settings/mcp"} {
		res, body := send(http.MethodGet, app+path, "", "", false)
		if res.StatusCode != http.StatusOK || !strings.Contains(body, "<html") || res.Header.Get("WWW-Authenticate") != "" {
			t.Errorf("%s = %d %q %.200s, want the web app", path, res.StatusCode, res.Header.Get("WWW-Authenticate"), body)
		}
	}
}
