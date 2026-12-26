// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
)

// gate is an add-on that decides what a signed-in person may do.
type gate struct {
	host addon.Host

	mu sync.Mutex
	// no refuses a question; nil refuses none.
	no func(addon.AuthzRequest) bool
	// down is how it fails to answer.
	down  error
	asked []addon.AuthzRequest
}

func (g *gate) addOn() addon.AddOn {
	return addon.AddOn{Name: "gate", Block: "gate", Authorizes: true, Build: func(h addon.Host) (addon.Parts, error) {
		g.host = h
		return addon.Parts{Authz: &addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.asked = append(g.asked, r)
			if g.down != nil {
				return false, g.down
			}
			return g.no == nil || !g.no(r), nil
		}}}, nil
	}}
}

func (g *gate) refuse(no func(addon.AuthzRequest) bool, down error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.no, g.down, g.asked = no, down, nil
}

func (g *gate) questions() []addon.AuthzRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked)
}

// refuses says no to everything about one object.
func refuses(kind addon.ObjectType, id int64) func(addon.AuthzRequest) bool {
	return func(r addon.AuthzRequest) bool { return r.ObjectType == kind && r.ObjectID == id }
}

// taskWithFile makes a task with a file in the workspace, and answers the
// paths of both.
func (s *Server) taskWithFile(userID, workspace int64) (task, file string) {
	s.t.Helper()
	data := base64.StdEncoding.EncodeToString([]byte("notes"))
	code, body := s.Call(userID, http.MethodPost, "/workspaces/"+b62(workspace)+"/tasks",
		`{"task":{"createdBy":"human","assignee":"human","title":"t","attachments":[{"filename":"a.txt","mimeType":"text/plain","data":"`+data+`"}]}}`)
	var rs struct {
		Task struct {
			ID          string `json:"id"`
			Attachments []struct {
				ID string `json:"id"`
			} `json:"attachments"`
		} `json:"task"`
	}
	if code/100 != 2 || json.Unmarshal([]byte(body), &rs) != nil || len(rs.Task.Attachments) != 1 {
		s.t.Fatalf("making a task: %d %s", code, body)
	}
	task = "/workspaces/" + b62(workspace) + "/tasks/" + rs.Task.ID
	return task, task + "/attachments/" + rs.Task.Attachments[0].ID
}

// allow presses Allow on a consent page, for workspace when the page asks
// which, and answers the status.
func (s *Server) allow(userID int64, path, workspace string) int {
	s.t.Helper()
	get := httptest.NewRequest(http.MethodGet, Origin+path+consentQuery, nil)
	s.SignIn(get, userID)
	page := httptest.NewRecorder()
	s.ServeHTTP(page, get)
	if page.Code != http.StatusOK {
		return page.Code
	}
	// value is what the page's first input of that name holds.
	value := func(name string) string {
		_, after, _ := strings.Cut(page.Body.String(), `name="`+name+`" value="`)
		v, _, _ := strings.Cut(after, `"`)
		return v
	}
	form := url.Values{"consent": {value("consent")}, "decision": {"allow"}, "access": {value("access")}, "workspace": {workspace}}
	post := httptest.NewRequest(http.MethodPost, Origin+path+consentQuery, strings.NewReader(form.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Origin", Origin)
	s.SignIn(post, userID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, post)
	return w.Code
}

// streams are a workspace's two ways to its live events: the server answers
// the first itself, and its REST router any other spelling of it.
func streams(workspace int64) []string {
	path := "/api/v1/workspaces/" + b62(workspace) + "/events"
	return []string{path, path + "/"}
}

// An add-on that says no to one workspace closes every door of a session to
// it, and leaves the others open.
func TestAnAddOnRefusesOneWorkspace(t *testing.T) {
	g := &gate{}
	s := Start(t, Options{AddOns: []addon.AddOn{g.addOn()}})
	s.AddUser(alice, "Alice")
	s.AddWorkspace(api, alice, "api")
	s.AddWorkspace(web, alice, "web")
	s.addTerminal(alice) // a session of api's
	task, file := s.taskWithFile(alice, api)
	_, otherFile := s.taskWithFile(alice, web)

	g.refuse(refuses(addon.ObjectWorkspace, api), nil)
	refused := []struct{ method, path, body string }{
		{http.MethodGet, "/workspaces/" + b62(api), ""},
		{http.MethodPatch, "/workspaces/" + b62(api), `{}`},
		{http.MethodDelete, "/workspaces/" + b62(api), ""},
		{http.MethodGet, "/workspaces/" + b62(api) + "/tasks", ""},
		{http.MethodPost, "/workspaces/" + b62(api) + "/tasks", `{"task":{"createdBy":"human","title":"no"}}`},
		{http.MethodGet, task, ""},
		{http.MethodPost, task + "/reply", `{"text":"no"}`},
		{http.MethodGet, file, ""},
		{http.MethodGet, "/sessions/" + b62(sessionID), ""},
		{http.MethodPost, "/sessions/" + b62(sessionID) + "/terminal/ticket", ""},
	}
	for _, r := range refused {
		if code, body := s.Call(alice, r.method, r.path, r.body); code != http.StatusForbidden || !strings.Contains(body, `"code":403`) {
			t.Errorf("%s %s: %d %s, want a 403", r.method, r.path, code, body)
		}
	}
	for _, path := range []string{"/workspaces/" + b62(web), "/workspaces/" + b62(web) + "/tasks", otherFile, "/workspaces", "/machines/" + b62(machineID)} {
		if code, body := s.Call(alice, http.MethodGet, path, ""); code == http.StatusForbidden || code >= 500 {
			t.Errorf("GET %s: %d %s", path, code, body)
		}
	}
	// What the check sees.
	g.refuse(refuses(addon.ObjectWorkspace, api), nil)
	s.Call(alice, http.MethodGet, file, "")
	s.Call(alice, http.MethodGet, "/sessions/"+b62(sessionID), "")
	want := []addon.AuthzRequest{
		{UserID: alice, Scope: "task_attachment:read", ObjectType: addon.ObjectWorkspace, ObjectID: api},
		{UserID: alice, Scope: "session:read", ObjectType: addon.ObjectWorkspace, ObjectID: api},
	}
	if got := g.questions(); !slices.Equal(got, want) {
		t.Errorf("asked %+v, want %+v", got, want)
	}

	at := s.at()
	token, err := s.tokens.CreateToken(b62(alice), "", "", "")
	s.must(err)
	for _, path := range append(streams(api), "/api/v1/sessions/"+b62(sessionID)+"/terminal") {
		if got := at(path, token); got.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s: %d, want 403", path, got.StatusCode)
		}
	}
	// The server does not see a client leave the second way for a while, so
	// only the first is left open here.
	for _, path := range []string{streams(web)[0], "/api/v1/events/stream"} {
		if got := at(path, token); got.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %d, want 200", path, got.StatusCode)
		}
	}
	for workspace, want := range map[int64]int{api: http.StatusForbidden, web: http.StatusFound} {
		if got := s.allow(alice, "/mcp/workspace/oauth2/authorize", b62(workspace)); got != want {
			t.Errorf("allowing an app into %s: %d, want %d", b62(workspace), got, want)
		}
	}
	if got := s.audited("auth.access.decide"); len(got) == 0 || slices.ContainsFunc(got, func(l string) bool { return l != "failure "+b62(alice)+" not_allowed" }) {
		t.Errorf("audit lines %q", got)
	}

	// A website is shared into the workspace the check allows, and not the
	// one it refuses.
	code, ticket := s.Call(alice, http.MethodPost, "/browser/ticket", "")
	var issued struct{ Ticket string }
	if err := json.Unmarshal([]byte(ticket), &issued); err != nil || code/100 != 2 {
		t.Fatalf("a browser ticket: %d %s", code, ticket)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ws, _, err := (&websocket.Dialer{}).Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/browser/connect?browser=b1&ticket="+url.QueryEscape(issued.Ticket),
		http.Header{"Host": {strings.TrimPrefix(Origin, "http://")}})
	s.must(err)
	defer ws.Close()
	answer := func() (frame struct{ Type, Origin, Error string }) {
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		s.must(ws.ReadJSON(&frame))
		return frame
	}
	answer() // the shares
	for _, share := range []struct {
		origin    string
		workspace int64
	}{{"https://no.example.com", api}, {"https://not-a-site", 0}} {
		s.must(ws.WriteJSON(map[string]any{"type": "announce", "origin": share.origin, "workspaceId": b62(share.workspace), "tools": []any{}}))
		if f := answer(); f.Type != "refused" || f.Origin != share.origin || share.workspace == api && f.Error != "you are not allowed to do this" {
			t.Errorf("sharing into %s: %+v", b62(share.workspace), f)
		}
	}

	// The terminal's machine is asked about after its workspace.
	g.refuse(refuses(addon.ObjectMachine, machineID), nil)
	if got := at("/api/v1/sessions/"+b62(sessionID)+"/terminal", token); got.StatusCode != http.StatusForbidden {
		t.Errorf("a terminal on a refused machine: %d", got.StatusCode)
	}

	// A refusal about no object names none.
	g.refuse(func(r addon.AuthzRequest) bool { return r.ObjectType == "" }, nil)
	s.Call(alice, http.MethodGet, "/workspaces", "")
	lines := s.Log()
	last := len(lines) - 1
	for last >= 0 && lines[last]["action"] != "auth.access.decide" {
		last--
	}
	if last < 0 || lines[last]["scope"] != "workspace:list" || lines[last]["object_type"] != nil || lines[last]["object_id"] != nil {
		t.Errorf("the audit line of a refused list: %v", lines[max(last, 0)])
	}

	// The account's doors, which name no object.
	g.refuse(func(r addon.AuthzRequest) bool { return r.ObjectType == "" }, nil)
	if got := at("/api/v1/events/stream", token); got.StatusCode != http.StatusForbidden {
		t.Errorf("the account's stream: %d", got.StatusCode)
	}
	if got := s.allow(alice, "/mcp/oauth2/authorize", ""); got != http.StatusForbidden {
		t.Errorf("the supervisor consent page: %d", got)
	}
	// Who is signed in, and signing out, are never asked about.
	g.refuse(func(addon.AuthzRequest) bool { return true }, nil)
	if code, body := s.Call(alice, http.MethodGet, "/auth/user", ""); code != http.StatusOK || len(g.questions()) != 0 {
		t.Errorf("who is signed in: %d %s, asked %v", code, body, g.questions())
	}
	g.refuse(nil, nil)
	if got := s.allow(alice, "/mcp/oauth2/authorize", ""); got != http.StatusFound {
		t.Errorf("the supervisor consent page, allowed: %d", got)
	}

	// An add-on that cannot answer is no yes, at any door.
	g.refuse(nil, io.ErrUnexpectedEOF)
	if code, body := s.Call(alice, http.MethodGet, "/workspaces/"+b62(web), ""); code != http.StatusServiceUnavailable || !strings.Contains(body, `"code":503`) {
		t.Errorf("a request while the add-on fails: %d %s", code, body)
	}
	for _, path := range append(streams(web), "/api/v1/events/stream", "/api/v1/sessions/"+b62(sessionID)+"/terminal") {
		if got := at(path, token); got.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("GET %s while the add-on fails: %d", path, got.StatusCode)
		}
	}
	if got := s.allow(alice, "/mcp/oauth2/authorize", ""); got != http.StatusServiceUnavailable {
		t.Errorf("the supervisor consent page while the add-on fails: %d", got)
	}
	// Host.Authorize answers as the server's own check does.
	ask := addon.AuthzRequest{UserID: alice, Scope: "project:read", ObjectType: addon.ObjectWorkspace, ObjectID: api}
	g.refuse(refuses(addon.ObjectWorkspace, api), nil)
	if ok, err := g.host.Authorize(t.Context(), ask); ok || err != nil {
		t.Errorf("a refused question: %v %v", ok, err)
	}
	g.refuse(nil, io.ErrUnexpectedEOF)
	if ok, err := g.host.Authorize(t.Context(), ask); ok || err == nil {
		t.Errorf("an unanswered question: %v %v", ok, err)
	}
}

// An open event stream is closed once the add-on says no.
func TestAnOpenStreamIsClosedOnANo(t *testing.T) {
	g := &gate{}
	s := Start(t, Options{AddOns: []addon.AddOn{g.addOn()}})
	s.AddUser(alice, "Alice")
	s.AddWorkspace(api, alice, "api")
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)

	for _, path := range append(streams(api), "/api/v1/events/stream") {
		g.refuse(nil, nil)
		r, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		s.must(err)
		r.Host = strings.TrimPrefix(Origin, "http://")
		s.SignIn(r, alice)
		// A transport of its own: the default one is the test's.
		res, err := (&http.Client{Transport: &http.Transport{}, Timeout: 10 * time.Second}).Do(r)
		s.must(err)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, res.StatusCode)
		}
		g.refuse(func(addon.AuthzRequest) bool { return true }, nil)
		if _, err := io.ReadAll(res.Body); err != nil {
			t.Errorf("%s was not closed: %v", path, err)
		}
		res.Body.Close()
	}
	// Each was closed once, and says so.
	if got := s.audited("auth.access.decide"); len(got) != 3 {
		t.Errorf("audit lines of the closed streams: %q", got)
	}
}

// An add-on that says it decides and gives no check does not start.
func TestAnAddOnWithoutItsCheckDoesNotStart(t *testing.T) {
	_, err := tryStart(t, Options{AddOns: []addon.AddOn{{Name: "gate", Block: "gate", Authorizes: true, Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{}, nil
	}}}})
	if err == nil || !strings.Contains(err.Error(), "Authorizes and Parts.Authz go together") {
		t.Errorf("started with %v", err)
	}
}

// An add-on whose route no one could be asked about keeps the server from
// starting, and says which route.
func TestAnAddOnWithAnUnnamedRouteDoesNotStart(t *testing.T) {
	for want, routes := range map[string]func(fiber.Router){
		"GET /api/v1/drafts has no name": func(r fiber.Router) {
			r.Get("/drafts", func(c fiber.Ctx) error { return nil })
		},
		"POST /api/v1/workspaces/:id has no name": func(r fiber.Router) {
			r.Post("/workspaces/:id", func(c fiber.Ctx) error { return nil })
		},
		"/api/v1/workspaces/:id.json names its object with part of a segment": func(r fiber.Router) {
			r.Get("/workspaces/:id.json", func(c fiber.Ctx) error { return nil }).Name("draft:read")
		},
	} {
		t.Run(monoflake.ID(len(want)).String(), func(t *testing.T) {
			_, err := tryStart(t, Options{AddOns: []addon.AddOn{{Name: "drafts", Block: "drafts", Build: func(addon.Host) (addon.Parts, error) {
				return addon.Parts{Routes: routes}, nil
			}}}})
			if err == nil || !strings.Contains(err.Error(), "add-on drafts: the route") || !strings.Contains(err.Error(), want) {
				t.Errorf("started with %v, want %q", err, want)
			}
		})
	}
}
