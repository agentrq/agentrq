// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const closedMessage = "This account is closed."

// closer is an add-on that closes accounts.
type closer struct {
	mu  sync.Mutex
	ids []int64
	err error
	// none leaves ClosedAccounts out.
	none bool
	host addon.Host
}

func (c *closer) addOn() addon.AddOn {
	ok := func(c fiber.Ctx) error { return c.SendString("in") }
	return addon.AddOn{
		Name: "closer", Block: "closer", Defaults: []byte("enabled: false\n"),
		Build: func(h addon.Host) (addon.Parts, error) {
			c.host = h
			parts := addon.Parts{
				ClosedAccounts: &addon.ClosedAccounts{
					List: func(context.Context) ([]int64, error) {
						c.mu.Lock()
						defer c.mu.Unlock()
						return c.ids, c.err
					},
					Pages:   []string{"/billing"},
					Message: closedMessage,
					Open:    []string{"billing:read"},
				},
				Routes: func(r fiber.Router) {
					r.Get("/closer/billing", ok).Name("billing:read")
					r.Get("/closer/other", ok).Name("closer:read")
				},
			}
			if c.none {
				parts.ClosedAccounts = nil
			}
			return parts, nil
		},
	}
}

// close makes ids the closed accounts and has the server read them.
func (c *closer) close(t *testing.T, ids ...int64) {
	t.Helper()
	c.mu.Lock()
	c.ids = ids
	c.mu.Unlock()
	if err := c.host.ClosedAccountsChanged(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// refusedAsClosed is whether an answer is the one a closed account gets.
func refusedAsClosed(status int, body string) bool {
	return status == http.StatusForbidden && body == `{"error":{"code":403,"message":"`+closedMessage+`","page":"/billing","reason":"account_closed"}}`
}

func TestAClosedAccountKeepsOnlyWhatIsItsPersons(t *testing.T) {
	c := &closer{}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	call := func(userID int64, method, path, body string) (int, string) { return s.Call(userID, method, path, body) }
	workspaces := func(userID int64) int { status, _ := call(userID, "GET", "/workspaces", ""); return status }

	if workspaces(alice) != http.StatusOK {
		t.Fatal("open, and refused")
	}
	if status, body := call(alice, "GET", "/auth/user", ""); status != http.StatusOK || strings.Contains(body, `"closed"`) {
		t.Errorf("an open account is told %d %s", status, body)
	}

	c.close(t, alice, addon.RootAccountID)

	for _, r := range []struct{ method, path, body string }{
		{"GET", "/workspaces", ""},
		{"POST", "/workspaces", `{"name":"new"}`},
		{"GET", "/workspaces/" + b62(api) + "/tasks", ""},
		{"POST", "/workspaces/" + b62(api) + "/tasks", `{"title":"t","assignee":"agent"}`},
		{"GET", "/pano", ""},
		{"GET", "/machines", ""},
		{"PUT", "/account/settings", `{}`},
		{"GET", "/closer/other", ""},
	} {
		if status, body := call(alice, r.method, r.path, r.body); !refusedAsClosed(status, body) {
			t.Errorf("%s %s: %d %s", r.method, r.path, status, body)
		}
	}
	// However its path is written: the gate goes by the route that answers,
	// not by the path asked. A redirect to the plain path is gated there.
	for _, path := range []string{
		"/WorkSpaces", "/workspaces/", "//workspaces", "/account/settings/%2e%2e/%2e%2e/workspaces",
		"/closer/billing/%2e%2e/other", "/closer%2fbilling", "/auth/user/../../workspaces",
	} {
		if status, body := call(alice, "GET", path, ""); status < http.StatusMultipleChoices && !refusedAsClosed(status, body) &&
			!strings.HasPrefix(body, `{"accountSettings"`) && !strings.Contains(body, `"id":"`+b62(alice)+`"`) && body != "in" {
			t.Errorf("GET %s: %d %.200s", path, status, body)
		}
		if _, body := call(alice, "GET", path, ""); strings.Contains(body, b62(api)) {
			t.Errorf("GET %s answered a closed account its workspaces: %.200s", path, body)
		}
	}
	for _, path := range []string{"/account/settings", "/account/export", "/closer/billing"} {
		if status, body := call(alice, "GET", path, ""); status != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, status, body)
		}
	}
	if status, body := call(alice, "GET", "/auth/user", ""); status != http.StatusOK || !strings.Contains(body, `"closed":{"message":"`+closedMessage+`","pages":["/billing"]}`) {
		t.Errorf("GET /auth/user: %d %s", status, body)
	}
	// Another account, root and the admins go on.
	if workspaces(bob) != http.StatusOK || workspaces(addon.RootAccountID) != http.StatusOK {
		t.Error("another account, or root, was closed with her")
	}
	if status, body := s.CallAdmin("GET", "/session", ""); status != http.StatusOK {
		t.Errorf("the admin pages: %d %s", status, body)
	}
	if status, _ := call(0, "GET", "/workspaces", ""); status != http.StatusUnauthorized {
		t.Errorf("nobody signed in: %d", status)
	}
	// Signing out works.
	if status, body := call(alice, "POST", "/auth/logout", ""); status >= http.StatusBadRequest {
		t.Errorf("sign out: %d %s", status, body)
	}

	c.close(t)
	if workspaces(alice) != http.StatusOK {
		t.Error("open again, and still refused")
	}

	// A closed account can still be deleted.
	c.close(t, alice)
	if status, body := call(alice, "DELETE", "/account", `{"confirmation":"DELETE ALL MY DATA"}`); status >= http.StatusBadRequest {
		t.Errorf("deleting a closed account: %d %s", status, body)
	}
}

// With the add-on off nobody is closed, whatever it would say.
func TestAnOffAddOnClosesNobody(t *testing.T) {
	c := &closer{ids: []int64{alice}}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}, Config: map[string]string{"closer": "enabled: false"}})
	if status, body := s.Call(alice, "GET", "/workspaces", ""); status != http.StatusOK {
		t.Errorf("%d %s", status, body)
	}
}

// A list that cannot be read at the start closes nobody.
func TestAListThatNeverAnsweredClosesNobody(t *testing.T) {
	c := &closer{ids: []int64{alice}, err: errors.New("down")}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	if status, body := s.Call(alice, "GET", "/workspaces", ""); status != http.StatusOK {
		t.Errorf("%d %s", status, body)
	}
}

func TestAClosedAccountHasNoLiveEvents(t *testing.T) {
	c := &closer{}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	open := func(userID int64, path string) *http.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		t.Cleanup(cancel)
		r, err := http.NewRequestWithContext(ctx, "GET", web.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.SignIn(r, userID)
		res, err := web.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	paths := []string{"/api/v1/events/stream", "/api/v1/workspaces/" + b62(api) + "/events"}
	var streams []*http.Response
	for _, path := range paths {
		res := open(alice, path)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		streams = append(streams, res)
	}

	c.close(t, alice)
	// The streams open are ended.
	for i, res := range streams {
		if _, err := io.Copy(io.Discard, bufio.NewReader(res.Body)); err != nil {
			t.Errorf("%s was not ended: %v", paths[i], err)
		}
	}
	for _, path := range paths {
		res := open(alice, path)
		body, _ := io.ReadAll(res.Body)
		if !refusedAsClosed(res.StatusCode, strings.TrimSpace(string(body))) || res.Header.Get("X-AgentRQ-Account-State") != "closed" {
			t.Errorf("%s: %d %s", path, res.StatusCode, body)
		}
	}
	if res := open(bob, "/api/v1/events/stream"); res.StatusCode != http.StatusOK {
		t.Errorf("another account's: %d", res.StatusCode)
	}
}

func TestAClosedAccountsAgentIsRefused(t *testing.T) {
	c := &closer{}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	agent, other := s.Agent(alice, api), s.Agent(bob, web)
	create := func(a *Agent) (string, bool) {
		return a.Tool("task", "create", map[string]any{"title": "a task", "body": "do it"})
	}
	if text, refused := create(agent); refused {
		t.Fatal(text)
	}

	c.close(t, alice)
	if text, refused := create(agent); !refused || text != closedMessage {
		t.Errorf("an agent connected before: %v %q", refused, text)
	}
	// Connecting still works, and says the same.
	if text, refused := create(s.Agent(alice, api)); !refused || text != closedMessage {
		t.Errorf("an agent connected after: %v %q", refused, text)
	}
	if text, refused := create(other); refused {
		t.Errorf("another account's: %s", text)
	}

	c.close(t)
	if text, refused := create(agent); refused {
		t.Errorf("open again: %s", text)
	}
}

// The account-wide server refuses the same, and neither server lets a new app
// into a closed account.
func TestAClosedAccountsAppsAreRefused(t *testing.T) {
	c := &closer{}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	token, err := s.tokens.CreateSupervisorToken(b62(alice), "", auth.SupervisorResource, "access")
	if err != nil {
		t.Fatal(err)
	}
	listWorkspaces := func() string {
		r := httptest.NewRequest("POST", "http://localhost/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"workspace","arguments":{"action":"list"}}}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Body.String()
	}
	const consent = "?redirect_uri=cursor://callback&response_type=code&state=s&code_challenge=47DEQpj8HBSa-_TImW-5JCeuQeRkm5NMpJWZG3hSuFU&code_challenge_method=S256"
	authorize := func(path string) (int, string) {
		r := httptest.NewRequest("GET", "http://localhost"+path+consent, nil)
		s.SignIn(r, alice)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	pages := []string{"/mcp/oauth2/authorize", "/mcp/workspace/oauth2/authorize"}

	if got := listWorkspaces(); strings.Contains(got, closedMessage) || !strings.Contains(got, `"result"`) {
		t.Fatalf("open: %s", got)
	}
	for _, path := range pages {
		if status, body := authorize(path); status != http.StatusOK {
			t.Fatalf("%s, open: %d %.200s", path, status, body)
		}
	}
	c.close(t, alice)
	if got := listWorkspaces(); !strings.Contains(got, closedMessage) || !strings.Contains(got, `"isError":true`) {
		t.Errorf("closed: %s", got)
	}
	for _, path := range pages {
		if status, body := authorize(path); status != http.StatusForbidden || strings.TrimSpace(body) != closedMessage {
			t.Errorf("%s: %d %.200s", path, status, body)
		}
	}
}

var stamps = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)

// With no add-on that closes accounts, or with one that closes nobody, every
// answer is byte for byte the same.
func TestAnAddOnThatClosesNobodyChangesNoAnswer(t *testing.T) {
	answers := func(c *closer) []string {
		s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
		var out []string
		for _, userID := range []int64{alice, bob, 0} {
			for _, r := range []struct{ method, path, body string }{
				{"GET", "/auth/user", ""}, {"GET", "/auth/config", ""},
				{"GET", "/workspaces", ""}, {"GET", "/workspaces/" + b62(api), ""},
				{"GET", "/workspaces/" + b62(api) + "/tasks", ""}, {"GET", "/workspaces/" + b62(web) + "/tasks", ""},
				{"GET", "/pano", ""}, {"GET", "/machines", ""}, {"GET", "/events", ""}, {"GET", "/workflows", ""},
				{"GET", "/hooks", ""}, {"GET", "/skills", ""}, {"GET", "/account/settings", ""}, {"GET", "/account/presets", ""},
				{"GET", "/nothing-here", ""}, {"POST", "/workspaces", `{}`}, {"DELETE", "/workspaces/" + b62(1), ""},
				{"GET", "/closer/billing", ""}, {"GET", "/closer/other", ""},
			} {
				status, body := s.Call(userID, r.method, r.path, r.body)
				// When each server seeded its rows is all that may differ.
				body = stamps.ReplaceAllString(body, "TIME")
				out = append(out, r.method+" "+r.path+" "+b62(userID)+": "+strconv.Itoa(status)+" "+body)
			}
		}
		return out
	}
	without, with := answers(&closer{none: true}), answers(&closer{})
	for i, want := range without {
		if with[i] != want {
			t.Errorf("without the add-on's ClosedAccounts:\n%.300s\nwith it, closing nobody:\n%.300s", want, with[i])
		}
	}
}

// A closed account opens no terminal and shares no site: neither socket is
// opened for it, by a cookie or by a ticket made while it was open.
func TestAClosedAccountOpensNoSocket(t *testing.T) {
	c := &closer{}
	s := start(t, Options{AddOns: []addon.AddOn{c.addOn()}})
	const machine, session = int64(7001), int64(7002)
	for _, row := range []any{
		&model.Machine{ID: machine, UserID: alice},
		&model.Session{ID: session, UserID: alice, MachineID: machine, WorkspaceID: api},
	} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	forTerminal, err := s.tokens.CreateTerminalTicket(b62(alice), b62(alice), strconv.FormatInt(session, 10))
	if err != nil {
		t.Fatal(err)
	}
	forBrowser, err := s.tokens.CreateBrowserTicket(b62(alice), b62(alice))
	if err != nil {
		t.Fatal(err)
	}
	c.close(t, alice)

	get := func(path string, cookie bool) int {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		if cookie {
			s.SignIn(r, alice)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	terminal := "/api/v1/sessions/" + b62(session) + "/terminal"
	// Not found, not the answer for a machine that is not connected, which
	// says the session would have been served.
	if got := get(terminal, true); got != http.StatusNotFound {
		t.Errorf("a terminal by the cookie: %d", got)
	}
	if got := get(terminal+"?ticket="+forTerminal, false); got != http.StatusNotFound {
		t.Errorf("a terminal by a ticket: %d", got)
	}

	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	ws, res, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(web.URL, "http")+
		"/api/v1/browser/connect?browser=b1&ticket="+forBrowser, nil)
	if err == nil {
		ws.Close()
		t.Error("a browser was connected")
	} else if res == nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("a browser: %v %v", res, err)
	}
	var browsers int64
	s.db.Model(&model.SiteBrowser{}).Count(&browsers)
	if browsers != 0 {
		t.Errorf("%d browsers stored for a closed account", browsers)
	}
}
