// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/gofiber/fiber/v3"
)

const testJWTSecret = "test-secret-for-events-handler"

func TestNewRequiresJWTSecretBeforeInitialization(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected an error when the JWT secret is missing")
	}
	var onlyAPI Config
	onlyAPI.Auth.APIJWTSecret = "api"
	if _, err := New(onlyAPI); err == nil || err.Error() != "auth: MCP JWT secret must be configured" {
		t.Fatalf("only the API secret: %v", err)
	}
}

func newTestTokenService(t *testing.T) auth.TokenService {
	t.Helper()
	return auth.NewTokenService(auth.TokenConfig{APISecret: testJWTSecret, MCPSecret: testJWTSecret})
}

func newTestToken(t *testing.T, svc auth.TokenService, userID string) string {
	t.Helper()
	token, err := svc.CreateToken(userID, userID, userID+"@example.com", "Test User", "")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	return token
}

// connect opens an SSE request against srv and returns the response once the
// header block has been received. The caller cancels ctx to end the stream.
//
// The crud.Controller is nil throughout this file: it is only consulted for a
// workspace-scoped stream that gets past the ID check, and none of these tests
// reach that point.
func connect(t *testing.T, srv *httptest.Server, path, token string, timeout time.Duration) (*http.Response, context.CancelFunc, time.Duration) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	if err != nil {
		cancel()
		t.Fatalf("NewRequest: %v", err)
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "at", Value: token})
	}

	start := time.Now()
	resp, err := srv.Client().Do(req)
	elapsed := time.Since(start)
	if err != nil {
		cancel()
		t.Fatalf("request did not return within %s: %v", timeout, err)
	}
	return resp, cancel, elapsed
}

// The regression this file exists for.
//
// The handler set its SSE headers but never flushed them, so net/http held the
// whole response in its buffer until the first published event or the 30-second
// keepalive tick. A client therefore saw nothing at all on connect, and
// EventSource — which only fires `onopen` once headers arrive — reported a
// perfectly healthy stream as disconnected for up to half a minute.
//
// A 3-second deadline is well past what a local connect needs and far short of
// the 30-second tick, so this fails outright against the unflushed handler.
func TestEventsHandlerSendsHeadersOnConnect(t *testing.T) {
	tokenSvc := newTestTokenService(t)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokenSvc), tokenSvc))
	defer srv.Close()

	resp, cancel, elapsed := connect(t, srv, "/", newTestToken(t, tokenSvc, "user-1"), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q, want %q", got, "text/event-stream")
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want %q", got, "no-cache")
	}
	if elapsed > 2*time.Second {
		t.Errorf("headers took %s to arrive; they should be flushed on connect", elapsed)
	}
}

func TestEventsHandlerStreamsPublishedEvents(t *testing.T) {
	tokenSvc := newTestTokenService(t)
	bus := eventbus.New()
	srv := httptest.NewServer(eventsHandler(nil, bus, auth.NewAuthenticator(tokenSvc), tokenSvc))
	defer srv.Close()

	resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokenSvc, "user-1"), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	// Safe to publish now: the handler subscribes before it flushes, so the
	// returned headers mean the subscription is already registered.
	bus.Publish(0, "user-1", eventbus.Event{Type: "task.created", Payload: map[string]string{"id": "abc"}})

	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil {
		t.Fatalf("reading event: %v", err)
	}
	if !strings.HasPrefix(line, "data: ") {
		t.Errorf("line = %q, want an SSE data line", line)
	}
	if !strings.Contains(line, "task.created") {
		t.Errorf("line = %q, want it to carry the published event type", line)
	}
}

// A page cannot see an SSE comment, so a heartbeat sent as one leaves it no
// way to tell a quiet stream from a dead one. It must be a named event.
func TestEventsHandlerSendsAVisiblePing(t *testing.T) {
	old := streamPingInterval
	streamPingInterval = 20 * time.Millisecond
	t.Cleanup(func() { streamPingInterval = old })

	tokenSvc := newTestTokenService(t)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokenSvc), tokenSvc))
	defer srv.Close()

	resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokenSvc, "user-1"), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	r := bufio.NewReader(resp.Body)
	event, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("reading ping: %v", err)
	}
	data, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("reading ping data: %v", err)
	}
	if event != "event: ping\n" || data != "data: {}\n" {
		t.Errorf("ping = %q %q, want a named ping event", event, data)
	}
}

func TestEventsHandlerDoesNotLeakEventsAcrossUsers(t *testing.T) {
	tokenSvc := newTestTokenService(t)
	bus := eventbus.New()
	srv := httptest.NewServer(eventsHandler(nil, bus, auth.NewAuthenticator(tokenSvc), tokenSvc))
	defer srv.Close()

	resp, cancel, _ := connect(t, srv, "/", newTestToken(t, tokenSvc, "user-1"), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	bus.Publish(0, "someone-else", eventbus.Event{Type: "task.created"})

	// Nothing addressed to user-1 was published, so the stream must stay silent
	// rather than deliver another user's event. The read runs in a goroutine
	// because the response body has no read deadline to set; cancelling the
	// request in the deferred cancel unblocks it.
	received := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		if n, err := resp.Body.Read(buf); err == nil && n > 0 {
			received <- string(buf[:n])
		}
	}()

	select {
	case data := <-received:
		t.Errorf("received %q, want nothing for a different user", data)
	case <-time.After(300 * time.Millisecond):
		// Silence is the pass condition.
	}
}

func TestEventsHandlerRejectsUnauthenticated(t *testing.T) {
	tokenSvc := newTestTokenService(t)
	srv := httptest.NewServer(eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokenSvc), tokenSvc))
	defer srv.Close()

	tests := []struct {
		name   string
		cookie string
	}{
		{name: "no cookie", cookie: ""},
		{name: "malformed token", cookie: "not-a-jwt"},
		{name: "token signed with another secret", cookie: newTestToken(t,
			auth.NewTokenService(auth.TokenConfig{APISecret: "a-different-secret", MCPSecret: "a-different-secret"}), "user-1")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, cancel, _ := connect(t, srv, "/", tt.cookie, 3*time.Second)
			defer cancel()
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnauthorized)
			}
		})
	}
}

func TestEventsHandlerRejectsUnparseableWorkspaceID(t *testing.T) {
	tokenSvc := newTestTokenService(t)

	// A ServeMux is needed here so the {id} wildcard populates PathValue; the
	// bare handler used elsewhere in this file always sees an empty id, which is
	// the global-stream case.
	mux := http.NewServeMux()
	mux.Handle("/api/v1/workspaces/{id}/events", eventsHandler(nil, eventbus.New(), auth.NewAuthenticator(tokenSvc), tokenSvc))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// "0" is valid base62 but decodes to the zero ID, which is never a real
	// workspace — the check that rejects it runs before any repository access,
	// which is why a nil controller is safe here.
	resp, cancel, _ := connect(t, srv, "/api/v1/workspaces/0/events", newTestToken(t, tokenSvc, "user-1"), 3*time.Second)
	defer cancel()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusUnprocessableEntity)
	}
}

// A page is not a file, and the static handler must not be asked to find one.
// It opens the path to find out, and logs every miss — which is why navigating
// to /login wrote an error line for a request that then succeeded.
func TestSkipStaticHandler(t *testing.T) {
	cases := []struct {
		path string
		skip bool
		why  string
	}{
		{"/login", true, "an app route names no file"},
		{"/workspaces/0i7trFAL0PR", true, "nor does a nested one"},
		{"/", true, "the root is served by the fallback"},
		{"/index.html", true, "and so is the shell, so its base path can be injected"},
		{"/api/v1/workspaces", true, "the API is not static content"},
		{"/mcp", true, "neither is the MCP endpoint"},
		{"/admin/v1/addons/notes/export.csv", true, "nor the admin API, whose route may end in a file's name"},
		{"/assets/index-a1b2c3.js", false, "a hashed asset is a real file"},
		{"/favicon.ico", false, "so is the favicon"},
		{"/robots.txt", false, "and robots.txt"},
		{"/manifest.webmanifest", false, "and the manifest"},
		{"/sw.js", false, "and the service worker"},
		{"/missing.js", false, "a missing asset is still worth reporting"},
		{"/.well-known/oauth-protected-resource", true, "a dot in a directory is not an extension"},
	}

	for _, tc := range cases {
		if got := skipStaticHandler(tc.path); got != tc.skip {
			t.Errorf("skipStaticHandler(%q) = %v, want %v: %s", tc.path, got, tc.skip, tc.why)
		}
	}
}

func TestNamesAFile(t *testing.T) {
	cases := map[string]bool{
		"/assets/app.js":   true,
		"/favicon.ico":     true,
		"/login":           false,
		"/":                false,
		"/a.b/c":           false, // the dot is in a directory, not the file
		"/a.b/c.d":         true,
		"":                 false,
		"/trailing/slash/": false,
	}
	for path, want := range cases {
		if got := namesAFile(path); got != want {
			t.Errorf("namesAFile(%q) = %v, want %v", path, got, want)
		}
	}
}

// The static handler really is bypassed for an app route, not merely allowed to
// miss: a file sitting at that exact path must still lose to the app.
func TestStaticHandlerIsBypassedForAppRoutes(t *testing.T) {
	public := fstest.MapFS{
		"assets/app.js": {Data: []byte("console.log(1)")},
		// A file named exactly like an app route. Serving this would mean the
		// static handler had been consulted after all.
		"login": {Data: []byte("STATIC FILE")},
	}

	app := fiber.New()
	app.Use("/", staticHandler(public))
	app.Get("/*", func(c fiber.Ctx) error { return c.SendString("APP SHELL") })

	cases := []struct {
		path string
		body string
	}{
		{"/login", "APP SHELL"},
		{"/assets/app.js", "console.log(1)"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		defer resp.Body.Close()
		buf := new(strings.Builder)
		if _, err := io.Copy(buf, resp.Body); err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", tc.path, resp.StatusCode)
		}
		if buf.String() != tc.body {
			t.Errorf("GET %s: body %q, want %q", tc.path, buf.String(), tc.body)
		}
	}
}

// A file the build lacks reaches the routes behind as a 404, so the app shell
// they answer with does not claim a page that is not there.
func TestStaticHandlerMissKeepsNotFound(t *testing.T) {
	app := fiber.New()
	app.Use("/", staticHandler(fstest.MapFS{"assets/app.js": {Data: []byte("PLAIN")}}))
	app.Get("/*", func(c fiber.Ctx) error { return c.SendString("APP SHELL") })

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/missing.html", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound || string(body) != "APP SHELL" {
		t.Errorf("GET /missing.html: %d %q, want 404 %q", resp.StatusCode, body, "APP SHELL")
	}
}

// A file is sent as the compressed copy the build carries beside it, the best
// one the client accepts, and as itself when there is none it accepts.
func TestStaticHandlerServesPrecompressedCopies(t *testing.T) {
	app := fiber.New()
	app.Use("/", staticHandler(fstest.MapFS{
		"assets/app.js":    {Data: []byte("PLAIN")},
		"assets/app.js.br": {Data: []byte("BROTLI")},
		"assets/app.js.gz": {Data: []byte("GZIP")},
		"assets/solo.css":  {Data: []byte("SOLO")},
	}))

	for _, tc := range []struct {
		path, accept, body, encoding, contentType string
	}{
		{"/assets/app.js", "gzip, deflate, br", "BROTLI", "br", "text/javascript"},
		{"/assets/app.js", "gzip", "GZIP", "gzip", "text/javascript"},
		{"/assets/app.js", "br;q=0, gzip", "GZIP", "gzip", "text/javascript"},
		{"/assets/app.js", "identity", "PLAIN", "", "text/javascript"},
		{"/assets/app.js", "", "PLAIN", "", "text/javascript"},
		{"/assets/solo.css", "br, gzip", "SOLO", "", "text/css"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.accept != "" {
			req.Header.Set("Accept-Encoding", tc.accept)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != tc.body || resp.Header.Get("Content-Encoding") != tc.encoding ||
			!strings.HasPrefix(resp.Header.Get("Content-Type"), tc.contentType) {
			t.Errorf("GET %s with %q: %q, Content-Encoding %q, Content-Type %q; want %q, %q, %s",
				tc.path, tc.accept, body, resp.Header.Get("Content-Encoding"), resp.Header.Get("Content-Type"),
				tc.body, tc.encoding, tc.contentType)
		}
		if tc.encoding != "" && resp.Header.Get("Vary") != "Accept-Encoding" {
			t.Errorf("GET %s with %q: Vary %q, want Accept-Encoding", tc.path, tc.accept, resp.Header.Get("Vary"))
		}
	}
}

// A file whose name changes with its content is kept for a year, its compressed
// copy too; one with a fixed name, and a miss, are never kept.
func TestStaticHandlerLetsHashedFilesBeKept(t *testing.T) {
	app := fiber.New()
	app.Use("/", staticHandler(fstest.MapFS{
		"assets/app-Ab3_x-9Z.js":      {Data: []byte("PLAIN")},
		"assets/app-Ab3_x-9Z.js.gz":   {Data: []byte("GZIP")},
		"drawers/mermaid-0123abcd.js": {Data: []byte("DRAWER")},
		"drawers/mermaid.html":        {Data: []byte("FRAME")},
		"drawers/mermaid.js":          {Data: []byte("OLD NAME")},
		"sw.js":                       {Data: []byte("WORKER")},
		"index.html":                  {Data: []byte("SHELL")},
		"manifest.webmanifest":        {Data: []byte("{}")},
	}))
	app.Get("/*", func(c fiber.Ctx) error { return c.Status(fiber.StatusNotFound).SendString("Not Found") })

	for _, tc := range []struct {
		path, accept string
		code         int
		kept         bool
	}{
		{"/assets/app-Ab3_x-9Z.js", "", http.StatusOK, true},
		{"/assets/app-Ab3_x-9Z.js", "gzip", http.StatusOK, true},
		{"/drawers/mermaid-0123abcd.js", "", http.StatusOK, true},
		{"/assets/missing-00000000.js", "", http.StatusNotFound, false},
		{"/drawers/mermaid-01234567.js", "", http.StatusNotFound, false},
		{"/drawers/mermaid.html", "", http.StatusOK, false},
		{"/drawers/mermaid.js", "", http.StatusOK, false},
		{"/sw.js", "", http.StatusOK, false},
		{"/manifest.webmanifest", "", http.StatusOK, false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.accept != "" {
			req.Header.Set("Accept-Encoding", tc.accept)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		resp.Body.Close()
		kept := resp.Header.Get("Cache-Control") == hashedFileCacheControl
		if resp.StatusCode != tc.code || kept != tc.kept {
			t.Errorf("GET %s (Accept-Encoding %q): %d, Cache-Control %q; want %d, kept %v",
				tc.path, tc.accept, resp.StatusCode, resp.Header.Get("Cache-Control"), tc.code, tc.kept)
		}
	}
}

func TestNamesHashedFile(t *testing.T) {
	for path, want := range map[string]bool{
		"/assets/TaskDetailView-Cxwt16q0.js": true,
		"/assets/index-SbeCfbA7.css":         true,
		"/drawers/math-89abcdef.js":          true,
		"/drawers/math.js":                   false,
		"/drawers/math-89ABCDEF.js":          false,
		"/drawers/math-89abcdef.html":        false,
		"/drawers/sub/math-89abcdef.js":      false,
		"/sw.js":                             false,
		"/index.html":                        false,
		"/x/assets/a-12345678.js":            false,
	} {
		if got := namesHashedFile(path); got != want {
			t.Errorf("namesHashedFile(%q) = %v, want %v", path, got, want)
		}
	}
}

// A browser revalidating a file with the date it was given still gets the
// file: an embedded file's date is the same in every release, so a 304 would
// keep a new sw.js from ever being seen.
func TestStaticHandlerNeverAnswersNotModified(t *testing.T) {
	app := fiber.New()
	app.Use("/", staticHandler(fstest.MapFS{
		"sw.js":    {Data: []byte("PLAIN")},
		"sw.js.gz": {Data: []byte("GZIP")},
	}))

	for _, accept := range []string{"", "gzip"} {
		req := httptest.NewRequest(http.MethodGet, "/sw.js", nil)
		req.Header.Set("If-Modified-Since", "Mon, 01 Jan 0001 00:00:00 GMT")
		if accept != "" {
			req.Header.Set("Accept-Encoding", accept)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("GET /sw.js with %q: %v", accept, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Last-Modified") != "" {
			t.Errorf("GET /sw.js with %q: %d, Last-Modified %q; want 200 and none",
				accept, resp.StatusCode, resp.Header.Get("Last-Modified"))
		}
	}
}

// The whole app serves the web build it is given, the index.html behind every
// app route included, without reading the working directory.
func TestTheAppServesItsWebBuild(t *testing.T) {
	a := newTestApp(t)
	for _, tc := range []struct {
		path string
		code int
		body string
	}{
		{"/", http.StatusOK, "window.__AGENTRQ_BASE_PATH__"},
		{"/workspaces/1/tasks", http.StatusOK, `<script src="/assets/app.js">`},
		{"/assets/app.js", http.StatusOK, "console.log(1)"},
		{"/assets/missing.js", http.StatusNotFound, "Not Found"},
		// The admin pages are the app's too; its API under /admin/v1/ never
		// answers with the shell: unsigned, the session check refuses first,
		// and signed in a missing route is a 404 (TestAdminClusterIsNotFoundWhenOff).
		{"/admin", http.StatusOK, "window.__AGENTRQ_BASE_PATH__"},
		{"/admin/config", http.StatusOK, "window.__AGENTRQ_BASE_PATH__"},
		{"/admin/hooks", http.StatusOK, "window.__AGENTRQ_BASE_PATH__"},
		{"/admin/config?tab=cluster", http.StatusOK, "window.__AGENTRQ_BASE_PATH__"},
		{"/admin/v1/missing", http.StatusUnauthorized, `{"error":"admin session required"}`},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost"+tc.path, nil)
		rr := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rr, req)
		if rr.Code != tc.code || !strings.Contains(rr.Body.String(), tc.body) {
			t.Errorf("GET %s answered %d %.80q, want %d with %q", tc.path, rr.Code, rr.Body.String(), tc.code, tc.body)
		}
	}
}

// The public stats stream is gone: its path, and anything else under /pub/,
// is not found, never an event stream and never the app shell, while a page
// path still gets the shell.
func TestPubIsNotFound(t *testing.T) {
	a := newTestApp(t)
	for _, path := range []string{"/pub/stats", "/pub/anything"} {
		rr := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil))
		if rr.Code != http.StatusNotFound || strings.Contains(rr.Body.String(), "<html") || rr.Header().Get("Content-Type") == "text/event-stream" {
			t.Errorf("GET %s = %d %q %q, want a 404", path, rr.Code, rr.Header().Get("Content-Type"), rr.Body.String())
		}
	}
	rr := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://localhost/publications", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<html") {
		t.Errorf("GET /publications = %d %q, want the app shell", rr.Code, rr.Body.String())
	}
}

func TestAdminStatsRouteRemoved(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) { cfg.Auth.RootAccessToken = testRootToken })
	if code, body := adminGet(t, a, "/admin/v1/stats"); code != http.StatusNotFound {
		t.Fatalf("retired admin stats endpoint answered %d %s", code, body)
	}
}
