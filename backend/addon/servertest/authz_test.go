// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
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
	code, _, _ := strings.Cut(s.press(userID, path, workspace), " ")
	n, err := strconv.Atoi(code)
	s.must(err)
	return n
}

// press is allow, answering the status, the headers and the body.
func (s *Server) press(userID int64, path, workspace string) string {
	s.t.Helper()
	get := httptest.NewRequest(http.MethodGet, Origin+path+consentQuery, nil)
	s.SignIn(get, userID)
	page := httptest.NewRecorder()
	s.ServeHTTP(page, get)
	if page.Code != http.StatusOK {
		return fmt.Sprintf("%d %v %q", page.Code, page.Header(), page.Body)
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
	return fmt.Sprintf("%d %v %q", w.Code, w.Header(), w.Body)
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
	s := Start(t, Options{AddOns: []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn(), g.addOn()}})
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
		if code, body := s.Call(alice, r.method, r.path, r.body); code != http.StatusNotFound || !strings.Contains(body, `"code":404`) {
			t.Errorf("%s %s: %d %s, want a 404", r.method, r.path, code, body)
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
		if got := at(path, token); got.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", path, got.StatusCode)
		}
	}
	// The server does not see a client leave the second way for a while, so
	// only the first is left open here.
	for _, path := range []string{streams(web)[0], "/api/v1/events/stream"} {
		if got := at(path, token); got.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %d, want 200", path, got.StatusCode)
		}
	}
	for workspace, want := range map[int64]int{api: http.StatusNotFound, web: http.StatusFound} {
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
		if f := answer(); f.Type != "refused" || f.Origin != share.origin || share.workspace == api && f.Error != "no such workspace" {
			t.Errorf("sharing into %s: %+v", b62(share.workspace), f)
		}
	}

	// The terminal's machine is asked about after its workspace.
	g.refuse(refuses(addon.ObjectMachine, machineID), nil)
	if got := at("/api/v1/sessions/"+b62(sessionID)+"/terminal", token); got.StatusCode != http.StatusNotFound {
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
	s := Start(t, Options{AddOns: []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn(), g.addOn()}})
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

// created posts to a collection and answers the id of what it made.
func (s *Server) created(userID int64, path, body string) string {
	s.t.Helper()
	code, answer := s.Call(userID, http.MethodPost, path, body)
	var made map[string]struct {
		ID string `json:"id"`
	}
	if code/100 != 2 || json.Unmarshal([]byte(answer), &made) != nil {
		s.t.Fatalf("POST %s: %d %s", path, code, answer)
	}
	for _, m := range made {
		return m.ID
	}
	return ""
}

// What a refused object holds is not reached through the path of another one:
// the check is asked only about the object a path names first.
func TestARefusedObjectIsNotReachedThroughAnother(t *testing.T) {
	g := &gate{}
	s := Start(t, Options{AddOns: []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn(), g.addOn()}})
	s.AddUser(alice, "Alice")
	s.AddWorkspace(api, alice, "api")
	s.AddWorkspace(web, alice, "web")
	task, file := s.taskWithFile(alice, api)
	trigger := `{"workspaceId":"` + b62(web) + `","title":"build"}`
	closed, open := s.created(alice, "/events", `{"name":"closed"}`), s.created(alice, "/events", `{"name":"open"}`)
	closedTrigger, openTrigger := s.created(alice, "/events/"+closed+"/triggers", trigger), s.created(alice, "/events/"+open+"/triggers", trigger)
	closedFlow, openFlow := s.created(alice, "/workflows", `{"name":"closed"}`), s.created(alice, "/workflows", `{"name":"open"}`)
	step := `{"eventId":"` + open + `","workspaceId":"` + b62(web) + `","title":"test"}`
	closedStep, openStep := s.created(alice, "/workflows/"+closedFlow+"/steps", step), s.created(alice, "/workflows/"+openFlow+"/steps", step)

	refused := []string{b62(api), closed, closedFlow}
	g.refuse(func(r addon.AuthzRequest) bool { return slices.Contains(refused, b62(r.ObjectID)) }, nil)
	through := func(path string) string { return strings.Replace(path, b62(api), b62(web), 1) }
	for _, r := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, through(task), "", http.StatusNotFound},
		{http.MethodDelete, through(task), "", http.StatusNotFound},
		{http.MethodGet, through(file), "", http.StatusNotFound},
		{http.MethodPatch, "/events/" + open + "/triggers/" + closedTrigger, trigger, http.StatusNotFound},
		{http.MethodDelete, "/events/" + open + "/triggers/" + closedTrigger, "", http.StatusNotFound},
		{http.MethodDelete, "/workflows/" + openFlow + "/steps/" + closedStep, "", http.StatusNotFound},
		{http.MethodDelete, "/events/" + closed + "/triggers/" + closedTrigger, "", http.StatusNotFound},
		{http.MethodDelete, "/workflows/" + closedFlow + "/steps/" + closedStep, "", http.StatusNotFound},
		// A refused event does not tell what it holds.
		{http.MethodDelete, "/events/" + closed + "/triggers/" + openTrigger, "", http.StatusNotFound},
		// HEAD runs what GET does.
		{http.MethodHead, "/workspaces/" + b62(api), "", http.StatusNotFound},
		// The allowed ones' own work, a list with a trailing slash too.
		{http.MethodGet, "/events/" + open + "/triggers/", "", http.StatusOK},
		{http.MethodPatch, "/events/" + open + "/triggers/" + openTrigger, trigger, http.StatusOK},
		{http.MethodDelete, "/events/" + open + "/triggers/" + openTrigger, "", http.StatusNoContent},
		{http.MethodGet, "/workflows/" + openFlow + "/steps/", "", http.StatusOK},
		{http.MethodDelete, "/workflows/" + openFlow + "/steps/" + openStep, "", http.StatusNoContent},
	} {
		if code, body := s.Call(alice, r.method, r.path, r.body); code != r.want {
			t.Errorf("%s %s: %d %s, want %d", r.method, r.path, code, body, r.want)
		}
	}
	// Nothing refused was changed on the way.
	g.refuse(nil, nil)
	for path, id := range map[string]string{"/events/" + closed + "/triggers": closedTrigger, "/workflows/" + closedFlow + "/steps": closedStep} {
		if _, body := s.Call(alice, http.MethodGet, path, ""); !strings.Contains(body, id) {
			t.Errorf("GET %s lost %s: %s", path, id, body)
		}
	}
}

// An object the add-on refuses, one nobody has and somebody else's are answered
// alike, byte for byte, at every door and whatever the request holds: any
// difference would tell which ids exist. So is an add-on that fails.
func TestARefusedObjectIsAnsweredAsOneThatIsNotThere(t *testing.T) {
	const bob, his, nobodys = 5002, 7003, 987654321
	g := &gate{}
	s := Start(t, Options{AddOns: []addon.AddOn{addontest.SignInAddOn(), addontest.AccountsAddOn(), g.addOn()}})
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddWorkspace(api, alice, "api")
	s.AddWorkspace(his, bob, "his")
	s.addTerminal(alice)
	expires := time.Now().Add(time.Hour)
	// Alice's is refused; Bob's is his own.
	for id, user := range map[int64]int64{501: alice, 502: bob} {
		s.must(s.db.Create(&model.Machine{ID: id, UserID: user, TokenHash: b62(id)}).Error)
		s.must(s.db.Create(&model.Session{ID: id, UserID: user, MachineID: id}).Error)
		s.must(s.db.Create(&model.PanoDoc{ID: id, UserID: user, Title: "doc", ExpiresAt: expires}).Error)
		s.must(s.db.Create(&model.Skill{ID: id, UserID: user, Name: map[int64]string{alice: "tdd", bob: "his"}[user]}).Error)
		s.must(s.db.Create(&model.Event{ID: id, UserID: user, Name: "e"}).Error)
		s.must(s.db.Create(&model.Workflow{ID: id, UserID: user, Name: "w"}).Error)
		s.must(s.db.Create(&model.Hook{ID: id, UserID: user, Name: "h"}).Error)
		s.must(s.db.Create(&model.HookRegistration{ID: id, UserID: user, HookID: id}).Error)
	}
	workspaces, others := [3]string{b62(api), b62(nobodys), b62(his)}, [3]string{b62(501), b62(nobodys), b62(502)}
	answer := func(method, path, body string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		r := httptest.NewRequest(method, Origin+path, strings.NewReader(body)).WithContext(ctx)
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		s.SignIn(r, alice)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return fmt.Sprintf("%d %v %q", w.Code, w.Header(), w.Body)
	}
	compare := func(want int, door string, ids [3]string, ask func(id string) string) {
		t.Helper()
		var got [3]string
		for i, id := range ids {
			got[i] = ask(id)
		}
		if got[0] != got[1] || got[0] != got[2] || !strings.HasPrefix(got[0], strconv.Itoa(want)+" ") {
			t.Errorf("%s, want %d alike:\n refused  %s\n nobody's %s\n Bob's    %s", door, want, got[0], got[1], got[2])
		}
	}
	doors := []struct {
		ids                [3]string
		method, path, body string
	}{
		{workspaces, http.MethodGet, "/workspaces/ID", ""},
		{workspaces, http.MethodHead, "/workspaces/ID", ""},
		{workspaces, http.MethodPatch, "/workspaces/ID", "{"},
		{workspaces, http.MethodPatch, "/workspaces/ID", "{}"},
		{workspaces, http.MethodGet, "/workspaces/ID/", ""},
		{workspaces, http.MethodGet, "/workspaces/ID/tasks", ""},
		{workspaces, http.MethodPost, "/workspaces/ID/tasks", "{}"},
		{workspaces, http.MethodGet, "/workspaces/ID/tasks/counts", ""},
		{workspaces, http.MethodPost, "/workspaces/ID/tasks/x/stop", ""},
		{workspaces, http.MethodPost, "/workspaces/ID/tasks/x/permission", "{}"},
		{workspaces, http.MethodPost, "/workspaces/ID/tasks/x/elicitation", "{}"},
		{workspaces, http.MethodGet, "/workspaces/ID/session", ""},
		{workspaces, http.MethodGet, "/workspaces/ID/acp-models", ""},
		{workspaces, http.MethodPost, "/workspaces/ID/agent/model", "{}"},
		{workspaces, http.MethodDelete, "/workspaces/ID/slack", ""},
		{workspaces, http.MethodGet, "/workspaces/ID/events", ""},
		{workspaces, http.MethodGet, "/WORKSPACES/ID/events", ""},
		{others, http.MethodGet, "/machines/ID", ""},
		{others, http.MethodDelete, "/machines/ID", ""},
		{others, http.MethodGet, "/machines/ID/acp-agents", ""},
		{others, http.MethodGet, "/machines/ID/sessions", ""},
		{others, http.MethodGet, "/machines/ID/agent-sign-in", ""},
		{others, http.MethodGet, "/sessions/ID", ""},
		{others, http.MethodDelete, "/sessions/ID", ""},
		{others, http.MethodPost, "/sessions/ID/terminal/ticket", ""},
		{others, http.MethodGet, "/sessions/ID/terminal", ""},
		{others, http.MethodGet, "/pano/ID", ""},
		{others, http.MethodPut, "/pano/ID", "{}"},
		{others, http.MethodPost, "/pano/ID/attachments", "{}"},
		{[3]string{"tdd", "gone", "his"}, http.MethodGet, "/skills/ID", ""},
		{[3]string{"tdd", "gone", "his"}, http.MethodPatch, "/skills/ID", "{}"},
		{others, http.MethodGet, "/events/ID", ""},
		{others, http.MethodPost, "/events/ID/triggers", "{}"},
		{others, http.MethodDelete, "/events/ID/triggers/x", ""},
		{others, http.MethodGet, "/workflows/ID/tasks", ""},
		{others, http.MethodGet, "/workflows/ID/steps", ""},
		{others, http.MethodDelete, "/workflows/ID/steps/x", ""},
		{others, http.MethodPut, "/hooks/ID", ""},
		{others, http.MethodDelete, "/hooks/ID", ""},
		{others, http.MethodPatch, "/hooks/registrations/ID", ""},
		{others, http.MethodGet, "/hooks/registrations/ID/deliveries", ""},
	}
	for want, say := range map[int]func(){
		// The add-on knows Alice's alone, and says yes about any other.
		http.StatusNotFound: func() {
			g.refuse(func(r addon.AuthzRequest) bool { return r.ObjectID == api || r.ObjectID == 501 }, nil)
		},
		http.StatusServiceUnavailable: func() { g.refuse(nil, io.ErrUnexpectedEOF) },
	} {
		say()
		for _, d := range doors {
			compare(want, d.method+" "+d.path+" "+d.body, d.ids, func(id string) string {
				return answer(d.method, "/api/v1"+strings.Replace(d.path, "ID", id, 1), d.body)
			})
		}
		compare(want, "allowing an app", workspaces, func(id string) string {
			return s.press(alice, "/mcp/workspace/oauth2/authorize", id)
		})
	}
}

// Root is never asked about, and pays for no question: with the add-on on,
// each door reads the database as often as without it.
func TestRootPaysNothingForTheCheck(t *testing.T) {
	paths := []string{"/workspaces/" + b62(api), "/skills/tdd", "/sessions/" + b62(sessionID), "/sessions/" + b62(sessionID) + "/terminal"}
	reads := func(t *testing.T, o Options) map[string]int64 {
		s := Start(t, o)
		s.AddUser(addon.RootAccountID, "Root")
		s.AddWorkspace(api, addon.RootAccountID, "api")
		s.addTerminal(addon.RootAccountID)
		s.must(s.db.Create(&model.Skill{ID: 77, UserID: addon.RootAccountID, Name: "tdd"}).Error)
		token, err := s.tokens.CreateToken(b62(addon.RootAccountID), rootaccount.Email, "", "")
		s.must(err)
		// The least of many tries: the server's own work reads as well.
		count := func(path string) int64 {
			least := int64(math.MaxInt64)
			for range 30 {
				var n atomic.Int64
				r := httptest.NewRequest(http.MethodGet, Origin+"/api/v1"+path, nil)
				r.AddCookie(&http.Cookie{Name: "at", Value: token})
				s.FailDB(func(string, *gorm.DB) error { n.Add(1); return nil })
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				s.FailDB(nil)
				if w.Code == http.StatusForbidden || w.Code == http.StatusNotFound || w.Code >= 500 {
					t.Fatalf("GET %s as root: %d %s", path, w.Code, w.Body)
				}
				least = min(least, n.Load())
			}
			return least
		}
		out := map[string]int64{}
		for _, path := range paths {
			out[path] = count(path)
		}
		return out
	}
	g := &gate{no: func(addon.AuthzRequest) bool { return true }}
	var without, with map[string]int64
	t.Run("without", func(t *testing.T) { without = reads(t, Options{}) })
	t.Run("with", func(t *testing.T) { with = reads(t, Options{AddOns: []addon.AddOn{g.addOn()}}) })
	if !maps.Equal(with, without) {
		t.Errorf("root's reads with the add-on %v, without %v", with, without)
	}
	if got := g.questions(); len(got) != 0 {
		t.Errorf("asked about root: %+v", got)
	}
}
