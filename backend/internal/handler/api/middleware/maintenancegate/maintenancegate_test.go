// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maintenancegate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
)

type fake struct {
	now          entity.Maintenance
	in, left     int
	requestMark  bool
	leftAtAnswer int
	wait         func(ctx context.Context)
}

func (f *fake) Wait(ctx context.Context) { f.wait(ctx) }
func (f *fake) Now() entity.Maintenance  { return f.now }
func (f *fake) Admit() (func(), bool) {
	if f.now.Active() {
		return nil, false
	}
	f.in++
	return func() { f.left++ }, true
}

func (f *fake) serve(method, url string, header map[string]string, body string) *httptest.ResponseRecorder {
	h := New(f, []string{"mcp.example.com"}, func(id string) bool { return id == "s" })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requestMark, f.leftAtAnswer = writepass.Request(r.Context()), f.left
		w.WriteHeader(http.StatusTeapot)
	}))
	r := httptest.NewRequestWithContext(context.Background(), method, url, strings.NewReader(body))
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var on = entity.Maintenance{Phase: entity.MaintenanceOn, Round: 1, Message: "We move."}

func TestEverythingButTheAdminsIsRefused(t *testing.T) {
	f := &fake{now: on}
	for _, u := range []string{
		"GET /api/v1/workspaces", "GET /API/v1/Workspaces", "POST /api/v1/tasks", "GET /api/v1/auth/user", "POST /api/v1/auth/refresh",
		"GET /api/v1/daemon/connect", "GET /api/acp/v1", "GET /api/v1/events/stream", "POST /api/v1/hooks/in/abc", "GET /api/v1/public/addons/x/y",
		"GET /mcp", "POST /mcp", "POST /mcp/workspace", "GET /mcp/workspace", "POST /mcp/oauth2/token", "GET /mcp/oauth2/authorize",
		"POST /slack/events", "GET /slack/oauth/callback", "GET /storage/artifacts/x", "POST /", "DELETE /workspaces",
		"GET https://mcp.example.com/", "POST https://MCP.example.com:8443/", "GET https://mcp.example.com/oauth2/authorize",
	} {
		method, url, _ := strings.Cut(u, " ")
		w := f.serve(method, url, nil, "")
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "60" || w.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(w.Body.String(), `"reason":"maintenance"`) || !strings.Contains(w.Body.String(), "We move.") {
			t.Errorf("%s = %d %v %s", u, w.Code, w.Header(), w.Body)
		}
	}
	for _, u := range []string{
		"GET /", "GET /workspaces/abc", "HEAD /login", "GET /assets/index.js", "GET /manifest.webmanifest", "GET /slack/callback", "GET /auth.md",
		"POST /auth/admin/login", "GET /auth/admin/callback", "GET /admin/v1/maintenance", "POST /admin/v1/maintenance/end", "GET /admin",
		"GET /api/v1/maintenance", "OPTIONS /mcp", "GET /.well-known/oauth-protected-resource", "GET https://mcp.example.com/.well-known/oauth-authorization-server",
	} {
		method, url, _ := strings.Cut(u, " ")
		if w := f.serve(method, url, nil, ""); w.Code != http.StatusTeapot || f.requestMark {
			t.Errorf("%s = %d, want it through and unmarked", u, w.Code)
		}
	}
	if f.in != 0 {
		t.Errorf("%d let in", f.in)
	}
}

func TestOtherwiseEverythingPassesAndIsCounted(t *testing.T) {
	f := &fake{now: entity.Maintenance{Phase: entity.MaintenanceOff}}
	if w := f.serve(http.MethodPost, "/mcp", nil, "{}"); w.Code != http.StatusTeapot || !f.requestMark || f.in != 1 || f.leftAtAnswer != 0 || f.left != 1 {
		t.Errorf("%d, %+v", w.Code, f)
	}
	for _, header := range []map[string]string{{"Accept": "application/json, text/event-stream"}, {"Upgrade": "websocket"}} {
		f.in, f.left = 0, 0
		if w := f.serve(http.MethodGet, "/api/v1/events/stream", header, ""); w.Code != http.StatusTeapot || f.in != 1 || f.leftAtAnswer != 1 {
			t.Errorf("a stream is waited for: %v %+v", header, f)
		}
	}
}

func TestAnAgentIsAnsweredInItsOwnForm(t *testing.T) {
	ends := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	f := &fake{now: on}
	f.now.EndsAt = &ends
	for body, id := range map[string]string{`{"jsonrpc":"2.0","id":7,"method":"tools/call"}`: "7", `{"id":"a-b"}`: `"a-b"`, `[]`: "null", "nope": "null"} {
		w := f.serve(http.MethodPost, "/mcp", nil, body)
		var out struct {
			JSONRPC string
			ID      json.RawMessage
			Error   struct {
				Code    int
				Message string
				Data    struct {
					Reason      string
					Maintenance struct{ EndsAt time.Time }
				}
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		want := "AgentRQ is in maintenance mode now: nothing was saved. Wait and send the same again; it works once maintenance is over. It is expected to end at 03:04 UTC on January 2, 2026. The admin says: We move."
		if out.JSONRPC != "2.0" || string(out.ID) != id || out.Error.Code != rpcCode || out.Error.Message != want ||
			out.Error.Data.Reason != "maintenance" || !out.Error.Data.Maintenance.EndsAt.Equal(ends) {
			t.Errorf("%s: %s", body, w.Body)
		}
	}
}

func TestALinkOpenedInABrowserShowsAPage(t *testing.T) {
	f := &fake{now: on}
	f.now.Message = "<b>We move.</b>"
	w := f.serve(http.MethodGet, "/storage/artifacts/x", map[string]string{"Accept": "text/html,*/*"}, "")
	if w.Code != http.StatusServiceUnavailable || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(w.Body.String(), "&lt;b&gt;We move.") || w.Header().Get("Retry-After") == "" {
		t.Errorf("%d %v %s", w.Code, w.Header(), w.Body)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Now()
	for in, want := range map[time.Duration]int{-time.Hour: 10, 5 * time.Second: 10, 30 * time.Second: 30, time.Hour: 60} {
		at := now.Add(in)
		if got := retryAfter(&at, now); got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
}

// A session's stream waits instead of being refused, and is let go once it is
// over, as this server stops, or as the client leaves.
func TestAnAgentsStreamIsHeld(t *testing.T) {
	beat, spread := holdBeat, holdSpread
	defer func() { holdBeat, holdSpread = beat, spread }()
	holdBeat, holdSpread = 5*time.Millisecond, time.Millisecond
	header := map[string]string{"Accept": "text/event-stream", "Mcp-Session-Id": "s"}
	const said = ": maintenance\n\n"

	beats := 0
	f := &fake{now: on}
	f.wait = func(ctx context.Context) {
		if beats++; beats < 3 {
			<-ctx.Done()
			return
		}
		f.now.Phase = entity.MaintenanceOff
	}
	w := f.serve(http.MethodGet, "/mcp/workspace", header, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "text/event-stream" || w.Body.String() != strings.Repeat(said, 3) || !w.Flushed || f.in != 0 {
		t.Errorf("%d %v %q", w.Code, w.Header(), w.Body)
	}

	f = &fake{now: on, wait: func(context.Context) {}}
	if w := f.serve(http.MethodGet, "https://mcp.example.com/", header, ""); w.Body.String() != said {
		t.Errorf("as the server stops: %q", w.Body)
	}

	left, leave := context.WithCancel(t.Context())
	r := httptest.NewRequestWithContext(left, http.MethodGet, "/mcp", nil)
	f = &fake{now: on, wait: func(context.Context) { leave() }}
	gone := httptest.NewRecorder()
	hold(gone, r, f)
	if gone.Body.String() != said {
		t.Errorf("as the client leaves: %q", gone.Body)
	}
	holdSpread = time.Hour
	soon, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	f = &fake{now: on, wait: func(context.Context) { f.now.Phase = entity.MaintenanceOff }}
	hold(httptest.NewRecorder(), httptest.NewRequestWithContext(soon, http.MethodGet, "/mcp", nil), f)
	f.wait = func(context.Context) { f.now.Phase = entity.MaintenanceOff }
	hold(httptest.NewRecorder(), r, f)
	f.now = on
	hold(noFlush{httptest.NewRecorder()}, r, f) // nothing gets through to it

	delete(header, "Mcp-Session-Id")
	for _, id := range []string{"", "made up"} {
		if id != "" {
			header["Mcp-Session-Id"] = id
		}
		if w := f.serve(http.MethodGet, "/mcp", header, ""); w.Code != http.StatusServiceUnavailable {
			t.Errorf("a stream of session %q: %d", id, w.Code)
		}
	}
}

// Fiber's handlers see the request's mark, and what one leaves running is a
// job once it has answered.
func TestTheMarkReachesFiber(t *testing.T) {
	app := fiber.New()
	app.Use(Mark)
	var kept context.Context
	app.Get("/api/v1/x", func(c fiber.Ctx) error {
		if kept = c.Context(); !writepass.Request(kept) {
			t.Error("a REST request has no mark")
		}
		return nil
	})
	h := New(&fake{}, nil, nil)(adaptor.FiberApp(app))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/x", nil))
	if kept == nil || writepass.Request(kept) {
		t.Error("it is a request's still after it")
	}
}

type noFlush struct{ http.ResponseWriter }

func TestAnAnswerToAPingPasses(t *testing.T) {
	f := &fake{now: on}
	session := map[string]string{"Mcp-Session-Id": "s"}
	if w := f.serve(http.MethodPost, "/mcp/workspace", session, `{"jsonrpc":"2.0","id":3,"result":{}}`); w.Code != http.StatusTeapot || !f.requestMark || f.in != 0 {
		t.Errorf("%d, marked %v, counted %d", w.Code, f.requestMark, f.in)
	}
	long := `{"jsonrpc":"2.0","id":3,"result":"` + strings.Repeat("x", maxAnswer) + `"}`
	for _, body := range []string{`{"jsonrpc":"2.0","id":3,"method":"tools/call"}`, `{"jsonrpc":"2.0","result":{}}`, `{"jsonrpc":"2.0","method":"notifications/x"}`, `[{"id":3}]`, "", long} {
		w := f.serve(http.MethodPost, "/mcp/workspace", session, body)
		if w.Code != http.StatusServiceUnavailable || strings.Contains(body, `"id":3,`) != strings.Contains(w.Body.String(), `"id":3`) {
			t.Errorf("%.60s: %d %s", body, w.Code, w.Body)
		}
	}
	if w := f.serve(http.MethodPost, "/mcp/workspace", nil, `{"id":3,"result":{}}`); w.Code != http.StatusServiceUnavailable {
		t.Errorf("of no session: %d", w.Code)
	}
	if w := f.serve(http.MethodDelete, "/mcp/workspace", session, ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("the end of a session: %d", w.Code)
	}
}
