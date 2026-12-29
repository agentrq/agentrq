// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
	"github.com/gorilla/websocket"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// team is what an add-on says of bob working on alice's account.
type team struct {
	host addon.Host
	mu   sync.Mutex
	in   bool
	down error
	// admin says bob is an admin of the account; postgres is Options.Postgres.
	admin, postgres bool
	// deleting is the add-on's Hooks.AccountDeleting, nil for none.
	// changed is its Hooks.TaskChanged.
	changed  func(tx *gorm.DB, t addon.Task) error
	deleting func(tx *gorm.DB, userID int64) error
}

func (m *team) set(in bool, down error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.in, m.down = in, down
}

// start is a server with alice, bob and alice's workspace, where bob is in.
func (m *team) start(t *testing.T, extra ...addon.AddOn) *Server {
	t.Helper()
	g := &signer{email: "alice@example.com"}
	a := g.addOn()
	build := a.Build
	a.Build = func(h addon.Host) (addon.Parts, error) {
		m.host = h
		parts, err := build(h)
		parts.Authn.Shared = func(_ context.Context, account int64) (bool, error) { return account == alice, nil }
		parts.Authn.WorksOn = func(_ context.Context, person, account int64) (bool, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.in && person == bob && account == alice, m.down
		}
		parts.Authn.Admin = func(_ context.Context, person, account int64) (bool, error) {
			return m.admin && person == bob && account == alice, nil
		}
		return parts, err
	}
	if m.deleting != nil {
		a.Hooks.AccountDeleting = func(tx *gorm.DB, userID int64, _ string, _ time.Time) error { return m.deleting(tx, userID) }
	}
	a.Hooks.TaskChanged = m.changed
	m.set(true, nil)
	s := Start(t, Options{AddOns: append(keeping(a), extra...), Hosts: map[string]http.Handler{idHost: provider(&g.email)}, Postgres: m.postgres})
	s.AddUser(alice, "Alice")
	s.AddUser(bob, "Bob")
	s.AddWorkspace(api, alice, "api")
	return s
}

// as sends a request as bob working on alice's account, or with a bearer token.
func as(s *Server, method, path, bearer, contentType, body string) *httptest.ResponseRecorder {
	s.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	r.Header.Set("Accept", "application/json, text/event-stream")
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	} else {
		token, err := s.tokens.CreateToken(b62(bob), b62(alice), "bob@example.com", "Bob", "")
		s.must(err)
		r.AddCookie(&http.Cookie{Name: "at", Value: token})
		r.Header.Set("X-AgentRQ-Page-Account", b62(alice))
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

// allow is bob allowing an app on the consent page of the server at prefix,
// and the tokens the app then gets.
func allow(t *testing.T, s *Server, prefix string, form url.Values) (access, refresh string) {
	t.Helper()
	const verifier = "a-code-verifier-long-enough-for-the-check-0123456789"
	sum := sha256.Sum256([]byte(verifier))
	query := consentQuery + "&code_challenge_method=S256&code_challenge=" + base64.RawURLEncoding.EncodeToString(sum[:])
	page := as(s, http.MethodGet, prefix+"/oauth2/authorize"+query, "", "", "")
	consent := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(page.Body.String())
	if page.Code != http.StatusOK || consent == nil || !strings.Contains(page.Body.String(), `data-test="consent-organization">Northwind<`) {
		t.Fatalf("the consent page: %d %s", page.Code, page.Body)
	}
	form.Set("consent", consent[1])
	// The account-wide page asks how much to allow.
	if level := regexp.MustCompile(`name="access" value="([^"]+)" checked`).FindStringSubmatch(page.Body.String()); level != nil {
		form.Set("access", level[1])
	}
	form.Set("decision", "allow")
	decided := as(s, http.MethodPost, prefix+"/oauth2/authorize"+query, "", "application/x-www-form-urlencoded", form.Encode())
	to, err := url.Parse(decided.Header().Get("Location"))
	if err != nil || to.Query().Get("code") == "" {
		t.Fatalf("allowing: %d %s %v", decided.Code, decided.Body, err)
	}
	return exchange(t, s, prefix, url.Values{"grant_type": {"authorization_code"}, "code": {to.Query().Get("code")}, "code_verifier": {verifier}}, http.StatusOK)
}

func exchange(t *testing.T, s *Server, prefix string, form url.Values, want int) (access, refresh string) {
	t.Helper()
	w := as(s, http.MethodPost, prefix+"/oauth2/token", "", "application/x-www-form-urlencoded", form.Encode())
	var got struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if w.Code != want || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("%s: %d %s, want %d", prefix, w.Code, w.Body, want)
	}
	return got.Access, got.Refresh
}

func TestAMembersTokensEndWithTheirMembership(t *testing.T) {
	m := &team{}
	s := m.start(t)

	w := as(s, http.MethodGet, "/api/v1/workspaces/"+b62(api)+"/token", "", "", "")
	var got struct{ Token string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Token == "" {
		t.Fatalf("the workspace token: %d %s", w.Code, w.Body)
	}
	access, refresh := allow(t, s, "/mcp/workspace", url.Values{"workspace": {b62(api)}})
	wide, wideRefresh := allow(t, s, "/mcp", url.Values{})

	uses := map[string]struct{ path, token string }{
		"the token from the web app": {"/mcp/workspace", got.Token},
		"an app's on the workspace":  {"/mcp/workspace", access},
		"an app's on the account":    {"/mcp", wide},
	}
	check := func(want int, when string) {
		t.Helper()
		for name, u := range uses {
			if w := as(s, http.MethodPost, u.path, u.token, "application/json", initialize); w.Code != want {
				t.Errorf("%s, %s: %d, want %d: %s", name, when, w.Code, want, w.Body)
			}
		}
	}
	check(http.StatusOK, "while a member")
	enrol := func() *httptest.ResponseRecorder {
		return as(s, http.MethodPost, "/mcp", wide, "application/json", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"machines","arguments":{"action":"createEnrolmentCode"}}}`)
	}
	code := enrol()
	if code.Code != http.StatusOK || !strings.Contains(code.Body.String(), "agentrqd enroll") {
		t.Errorf("a member enrolling a machine: %d %s", code.Code, code.Body)
	}

	// An older server checks a token with the first key alone, as
	// ValidateToken does.
	for name, u := range uses {
		if _, err := s.tokens.ValidateToken(u.token); err == nil {
			t.Errorf("%s reads as the account's own", name)
		}
	}

	m.set(true, errors.New("down"))
	check(http.StatusServiceUnavailable, "with no answer")
	for prefix, token := range map[string]string{"/mcp/workspace": refresh, "/mcp": wideRefresh} {
		exchange(t, s, prefix, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}, http.StatusServiceUnavailable)
	}

	m.set(false, nil)
	check(http.StatusUnauthorized, "once removed")
	if w := enrol(); w.Code != http.StatusUnauthorized {
		t.Errorf("enrolling after removal: %d", w.Code)
	}
	exchange(t, s, "/mcp/workspace", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, http.StatusUnauthorized)
	exchange(t, s, "/mcp", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {wideRefresh}}, http.StatusUnauthorized)

	m.set(true, nil)
	next, _ := exchange(t, s, "/mcp/workspace", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, http.StatusOK)
	if _, err := s.tokens.ValidateToken(next); err == nil {
		t.Error("a renewed token lost the member")
	}
}

func TestARemovedMembersAgentsAreCutOff(t *testing.T) {
	m := &team{}
	s := m.start(t)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	token := func() string {
		w := as(s, http.MethodGet, "/api/v1/workspaces/"+b62(api)+"/token", "", "", "")
		var got struct{ Token string }
		s.must(json.Unmarshal(w.Body.Bytes(), &got))
		return got.Token
	}()
	wide, _ := allow(t, s, "/mcp", url.Values{})

	ended := func(next func() error) <-chan struct{} {
		over := make(chan struct{})
		go func() {
			defer close(over)
			for next() == nil {
			}
		}()
		return over
	}
	var session string // the last one a stream was opened for
	// stream opens an MCP session and its push stream.
	stream := func(path, bearer string) <-chan struct{} {
		t.Helper()
		id := as(s, http.MethodPost, path, bearer, "application/json", initialize).Header().Get("Mcp-Session-Id")
		session = id
		r, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		s.must(err)
		r.Host = "localhost"
		r.Header.Set("Accept", "text/event-stream")
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Mcp-Session-Id", id)
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		s.must(err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%s: %d %s", path, res.StatusCode, b)
		}
		return ended(func() error { _, err := res.Body.Read(make([]byte, 1<<10)); return err })
	}
	dial := func() (*websocket.Conn, *http.Response, error) {
		return (&websocket.Dialer{Subprotocols: []string{"agentrq.bridge.1"}}).Dial(
			"ws"+strings.TrimPrefix(srv.URL, "http")+"/api/acp/v1", http.Header{"Authorization": {"Bearer " + token}})
	}
	ws, res, err := dial()
	if err != nil {
		t.Fatal(res, err)
	}
	t.Cleanup(func() { ws.Close() })
	// listen opens a listen on a task, as the account-wide server is followed.
	const task = 4200103
	s.must(s.db.Create(&model.Task{ID: task, UserID: alice, WorkspaceID: api, Title: "one"}).Error)
	listen := func() <-chan struct{} {
		t.Helper()
		r, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"_meta":{`+
			`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},`+
			`"notifications":{"resourceSubscriptions":["agentrq://workspaces/`+b62(api)+`/tasks/`+b62(task)+`"]}}}`))
		s.must(err)
		r.Host = "localhost"
		for name, value := range map[string]string{"Authorization": "Bearer " + wide, "Content-Type": "application/json",
			"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2026-07-28", "Mcp-Method": "subscriptions/listen"} {
			r.Header.Set(name, value)
		}
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		s.must(err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("listen: %d", res.StatusCode)
		}
		return ended(func() error { _, err := res.Body.Read(make([]byte, 1<<10)); return err })
	}
	// question is a call that waits for a person's answer.
	question := func() <-chan struct{} {
		t.Helper()
		id := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize).Header().Get("Mcp-Session-Id")
		r, err := http.NewRequest(http.MethodPost, srv.URL+"/mcp/workspace", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"elicit","arguments":{`+
			`"taskId":"`+b62(task)+`","message":"which?","mode":"url","url":"https://example.com"}}}`))
		s.must(err)
		r.Host = "localhost"
		for name, value := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json",
			"Accept": "application/json, text/event-stream", "Mcp-Session-Id": id} {
			r.Header.Set(name, value)
		}
		res, err := (&http.Client{Transport: &http.Transport{}}).Do(r)
		s.must(err)
		t.Cleanup(func() { res.Body.Close() })
		if res.StatusCode != http.StatusOK {
			t.Fatalf("the question: %d", res.StatusCode)
		}
		return ended(func() error { _, err := res.Body.Read(make([]byte, 1<<10)); return err })
	}
	open := map[string]<-chan struct{}{
		"the workspace stream":  stream("/mcp/workspace", token),
		"the account's listen":  listen(),
		"the native connection": ended(func() error { _, _, err := ws.ReadMessage(); return err }),
		"a waiting question":    question(),
	}

	m.set(true, errors.New("down"))
	time.Sleep(300 * time.Millisecond) // it is asked every 50 ms
	for name, over := range open {
		select {
		case <-over:
			t.Errorf("%s closed while the add-on failed", name)
		default:
		}
	}
	// What the server must not refuse a connected agent is still served: an
	// answer to its ping, and a permission request, which gets a no.
	m.set(true, errors.New("down"))
	for name, body := range map[string]string{
		"a ping's answer":      `{"jsonrpc":"2.0","id":1,"result":{}}`,
		"a permission request": `{"jsonrpc":"2.0","method":"notifications/claude/channel/permission_request","params":{"request_id":"r","tool_name":"Bash","description":"d","input_preview":"p"}}`,
	} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace", strings.NewReader(body))
		for k, v := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json",
			"Accept": "application/json, text/event-stream", "Mcp-Session-Id": session} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK && w.Code != http.StatusAccepted {
			t.Errorf("%s with no answer about the member: %d %s", name, w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		in   bool
		down error
		want int
	}{{true, errors.New("down"), http.StatusServiceUnavailable}, {false, nil, http.StatusUnauthorized}} {
		m.set(tc.in, tc.down)
		if _, res, err := dial(); err == nil || res == nil || res.StatusCode != tc.want {
			t.Errorf("a new native connection: %v %v, want %d", res, err, tc.want)
		}
	}
	for name, over := range open {
		select {
		case <-over:
		case <-time.After(5 * time.Second):
			t.Errorf("%s is still open for a removed member", name)
		}
	}
}

// A card names the connection it came from to whoever reads the task, and a
// resume is sent what the connection was, its own token among it.
func TestAMemberCannotResumeTheOwnersNativeConnection(t *testing.T) {
	m := &team{}
	s := m.start(t)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	owners, err := s.tokens.CreateMCPToken(b62(alice), "", b62(api), "access")
	s.must(err)
	members, err := s.tokens.CreateMCPToken(b62(alice), auth.Member(b62(bob)), b62(api), "access")
	s.must(err)
	// dial connects, resuming id when there is one, and reads the welcome.
	dial := func(token, id string) (*websocket.Conn, string, bool) {
		t.Helper()
		header := http.Header{"Authorization": {"Bearer " + token}}
		if id != "" {
			header.Set("X-AgentRQ-Resume", id+":0")
		}
		ws, res, err := (&websocket.Dialer{Subprotocols: []string{"agentrq.bridge.1"}}).Dial(
			"ws"+strings.TrimPrefix(srv.URL, "http")+"/api/acp/v1", header)
		if err != nil {
			t.Fatal(res, err)
		}
		t.Cleanup(func() { ws.Close() })
		var welcome struct {
			ConnectionID string `json:"connectionId"`
			Resumed      bool   `json:"resumed"`
		}
		s.must(ws.ReadJSON(&welcome))
		return ws, welcome.ConnectionID, welcome.Resumed
	}
	for name, tc := range map[string]struct{ first, other string }{
		"the owner's by a member": {owners, members},
		"a member's by the owner": {members, owners},
	} {
		_, id, _ := dial(tc.first, "")
		if _, got, resumed := dial(tc.other, id); resumed || got == id || got == "" {
			t.Errorf("%s: resumed %v as %q", name, resumed, got)
		}
		if _, got, resumed := dial(tc.first, id); !resumed || got != id {
			t.Errorf("%s: its own resume answered %v %q", name, resumed, got)
		}
	}
}

// Once somebody has left an account, the tokens of the agents launched for it
// are refused, and what they had open closes: a copy may have left with them.
func TestSomebodyLeavingEndsLaunchedAgentsTokens(t *testing.T) {
	m := &team{}
	s := m.start(t)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	launch := func(number int64) string {
		token, err := s.tokens.CreateLaunchToken(b62(alice), b62(api), "", number)
		s.must(err)
		return token
	}
	before := launch(0)
	var byHand struct{ Token string }
	s.must(json.Unmarshal(as(s, http.MethodGet, "/api/v1/workspaces/"+b62(api)+"/token", "", "", "").Body.Bytes(), &byHand))
	opens := func(what, token string, status int) {
		t.Helper()
		if w := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize); w.Code != status {
			t.Errorf("%s: %d %s, want %d", what, w.Code, w.Body, status)
		}
	}
	opens("a launched agent's", before, http.StatusOK)
	ws, res, err := (&websocket.Dialer{Subprotocols: []string{"agentrq.bridge.1"}}).Dial(
		"ws"+strings.TrimPrefix(srv.URL, "http")+"/api/acp/v1", http.Header{"Authorization": {"Bearer " + before}})
	if err != nil {
		t.Fatal(res, err)
	}
	t.Cleanup(func() { ws.Close() })
	over := make(chan struct{})
	go func() {
		defer close(over)
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
		}
	}()

	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob}))
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Error("the native connection stayed")
	}
	opens("one launched before", before, http.StatusUnauthorized)
	opens("one launched since", launch(1), http.StatusOK)
	opens("one a person was given", byHand.Token, http.StatusOK)
}

// Somebody who deletes their own account leaves every account they worked on
// with it: the add-on ends those accounts' tokens in the same transaction.
func TestDeletingAnAccountEndsTheTokensOfThoseItWorkedOn(t *testing.T) {
	const carol, web = 99, 98
	m := &team{}
	var mu sync.Mutex
	var deletions int
	var refuse error = errors.New("not now")
	m.deleting = func(tx *gorm.DB, userID int64) error {
		mu.Lock()
		defer mu.Unlock()
		deletions++
		for _, account := range []int64{alice, carol} {
			if err := m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: account, PersonID: userID}); err != nil {
				return err
			}
		}
		return refuse
	}
	s := m.start(t)
	s.AddUser(carol, "Carol")
	s.AddWorkspace(web, carol, "web")
	old := map[string]string{}
	for account, workspace := range map[int64]int64{alice: api, carol: web} {
		token, err := s.tokens.CreateLaunchToken(b62(account), b62(workspace), "", 0)
		s.must(err)
		old[b62(account)] = token
	}
	opens := func(what string, status int) {
		t.Helper()
		for account, token := range old {
			if w := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize); w.Code != status {
				t.Errorf("%s, account %s: %d %s, want %d", what, account, w.Code, w.Body, status)
			}
		}
	}
	remove := func() int {
		status, _ := s.Call(bob, http.MethodDelete, "/account", `{"confirmation":"`+entity.AccountDeletionPhrase+`"}`)
		return status
	}

	if status := remove(); status < http.StatusBadRequest {
		t.Fatalf("deleted though the add-on refused: %d", status)
	}
	opens("after a deletion rolled back", http.StatusOK)

	mu.Lock()
	refuse = nil
	mu.Unlock()
	if status := remove(); status >= http.StatusMultipleChoices {
		t.Fatalf("not deleted: %d", status)
	}
	// At once, not at the next read of the numbers.
	opens("after the deletion", http.StatusUnauthorized)
	mu.Lock()
	defer mu.Unlock()
	if deletions != 2 {
		t.Errorf("asked %d times", deletions)
	}
}

// Nothing more goes to a connected machine of an account somebody just left,
// until it is checked again, however little it says.
func TestNothingIsSentToASilentMachineAfterSomebodyLeaves(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("old"), Enabled: true}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/daemon/connect", http.Header{"Authorization": {"Bearer old"}})
	s.must(err)
	t.Cleanup(func() { ws.Close() })
	registered, sent := make(chan struct{}), make(chan struct{}, 8)
	ws.SetPongHandler(func(string) error { close(registered); return nil })
	go func() {
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				return
			}
			sent <- struct{}{}
		}
	}()
	s.must(ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)))
	select {
	case <-registered:
	case <-time.After(5 * time.Second):
		t.Fatal("the server never registered the machine")
	}
	got := func(limit string) bool {
		s.Call(alice, "PATCH", "/machines/"+b62(machineID), `{"maxSessions":`+limit+`}`)
		select {
		case <-sent:
			return true
		case <-time.After(time.Second):
			return false
		}
	}
	if !got("3") {
		t.Fatal("a connected machine was not told of its limit")
	}
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob, Ask: []int64{machineID}}))
	if got("4") {
		t.Error("a machine that waits to be confirmed was sent to")
	}
}

// dialDaemon is an agentrqd's socket from an address: it says what it can do, and
// keeps the token it is sent.
func dialDaemon(t *testing.T, url, from, token string) (say func(wire.Op), sent func() string, code int) {
	t.Helper()
	dialer := websocket.Dialer{NetDial: (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(from)}}).Dial}
	ws, res, err := dialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/api/v1/daemon/connect", http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		if res == nil {
			t.Fatal(err)
		}
		return nil, nil, res.StatusCode
	}
	t.Cleanup(func() { ws.Close() })
	var mu sync.Mutex
	var renewed string
	pong := make(chan struct{}, 1)
	ws.SetPongHandler(func(string) error { pong <- struct{}{}; return nil })
	go func() {
		for {
			_, b, err := ws.ReadMessage()
			if err != nil {
				return
			}
			f, err := wire.Decode(b)
			if err != nil {
				continue
			}
			c, err := wire.ParseControl(f)
			var r wire.RenewToken
			if err == nil && c.Op == wire.OpRenewToken && json.Unmarshal(c.Body, &r) == nil {
				mu.Lock()
				renewed = r.Token
				mu.Unlock()
			}
		}
	}()
	// settled waits for the server to have read everything said so far.
	settled := func() {
		t.Helper()
		if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
			return
		}
		select {
		case <-pong:
		case <-time.After(5 * time.Second):
		}
	}
	say = func(op wire.Op) {
		t.Helper()
		body, _ := json.Marshal(wire.Hello{Version: "9.9.9", Capabilities: []string{wire.CapabilityRenewToken}})
		if op != wire.OpHello {
			body = []byte("{}")
		}
		f, err := wire.ControlFrame(wire.Control{Op: op, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := f.Encode()
		_ = ws.WriteMessage(websocket.BinaryMessage, raw)
		settled()
		// The answer is on its way once the pong is.
		time.Sleep(100 * time.Millisecond)
	}
	settled()
	say(wire.OpHello)
	return say, func() string { mu.Lock(); defer mu.Unlock(); return renewed }, http.StatusSwitchingProtocols
}

// After the account's person confirms an address, one token goes out. A second
// connection from there gets none, and the machine that was sent one gets in.
func TestAConfirmationBringsOneToken(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("old"), Enabled: true}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	say, sent, _ := dialDaemon(t, srv.URL, "127.0.0.1", "old")
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob, Ask: []int64{machineID}}))
	say(wire.OpHeartbeat)
	if sent() != "" {
		t.Fatal("renewed unasked")
	}
	if code, body := s.Call(alice, "POST", "/machines/"+b62(machineID)+"/confirm", `{"connectedFrom":"127.0.0.1"}`); code != http.StatusNoContent {
		t.Fatal(code, body)
	}
	say(wire.OpHeartbeat)
	token := sent()
	if token == "" {
		t.Fatal("no token after the yes")
	}
	_, second, _ := dialDaemon(t, srv.URL, "127.0.0.1", "old")
	if got := second(); got != "" {
		t.Error("a second connection was sent a token")
	}
	if _, page := s.Call(alice, "GET", "/machines/"+b62(machineID), ""); !strings.Contains(page, `"needsConfirmation":true`) {
		t.Error("the machine does not wait again:", page)
	}
	if _, _, code := dialDaemon(t, srv.URL, "127.0.0.1", token); code != http.StatusSwitchingProtocols {
		t.Error("the machine that was sent a token is answered", code)
	}
}

// A removal made in addon.WithAfterCommit holds here as soon as it commits.
func TestARemovalHoldsAsItCommits(t *testing.T) {
	m := &team{}
	s := m.start(t)
	token, err := s.tokens.CreateLaunchToken(b62(alice), b62(api), "", 0)
	s.must(err)
	ctx, done := addon.WithAfterCommit(t.Context())
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: alice, PersonID: bob})
	})
	done(err)
	s.must(err)
	if w := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize); w.Code != http.StatusUnauthorized {
		t.Error("right after the commit:", w.Code, w.Body)
	}
}

// The connectedSince the list gives names the connection to renew.
func TestARemovalRenewsTheConnectionsShown(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("old"), Enabled: true}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	say, sent, _ := dialDaemon(t, srv.URL, "127.0.0.1", "old")
	code, body := s.Call(alice, "GET", "/machines", "")
	var list struct {
		Machines []struct{ ConnectedSince time.Time }
	}
	s.must(json.Unmarshal([]byte(body), &list))
	if code != http.StatusOK || len(list.Machines) != 1 || list.Machines[0].ConnectedSince.IsZero() {
		t.Fatal(code, body)
	}
	ctx, done := addon.WithAfterCommit(t.Context())
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		shown := []addon.Connection{{MachineID: machineID, Since: list.Machines[0].ConnectedSince}}
		return m.host.MemberRemovedIn(tx, addon.MemberLeft{AccountID: alice, PersonID: bob, Renew: &shown})
	})
	done(err)
	s.must(err)
	say(wire.OpHeartbeat)
	if sent() == "" {
		t.Error("the machine shown was not renewed")
	}
}

// The call of its own transaction takes what was shown too: with nothing
// shown, a connected machine waits.
func TestARemovalShowingNoMachineRenewsNone(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("old"), Enabled: true}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	say, sent, _ := dialDaemon(t, srv.URL, "127.0.0.1", "old")
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob, Renew: &[]addon.Connection{}}))
	say(wire.OpHeartbeat)
	if sent() != "" {
		t.Error("renewed though not shown")
	}
	if _, page := s.Call(alice, "GET", "/machines/"+b62(machineID), ""); !strings.Contains(page, `"needsConfirmation":true`) {
		t.Error(page)
	}
}

// A machine that could not store its new token keeps the one it has and says
// so: it waits again, and the next yes makes another.
func TestATokenNotKeptIsSaidAndCanBeTriedAgain(t *testing.T) {
	m := &team{}
	s := m.start(t)
	s.must(s.db.Create(&model.Machine{ID: machineID, UserID: alice, Name: "box", TokenHash: machine.HashSecret("old"), Enabled: true}).Error)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	say, sent, _ := dialDaemon(t, srv.URL, "127.0.0.1", "old")
	s.must(m.host.MemberRemoved(t.Context(), addon.MemberLeft{AccountID: alice, PersonID: bob, Ask: []int64{machineID}}))
	yes := func() {
		t.Helper()
		if code, body := s.Call(alice, "POST", "/machines/"+b62(machineID)+"/confirm", `{"connectedFrom":"127.0.0.1"}`); code != http.StatusNoContent {
			t.Fatal(code, body)
		}
		say(wire.OpHeartbeat)
	}
	page := func() string {
		_, body := s.Call(alice, "GET", "/machines/"+b62(machineID), "")
		return body
	}
	yes()
	first := sent()
	if first == "" {
		t.Fatal("no token after the yes")
	}
	say(wire.OpTokenNotKept)
	if body := page(); !strings.Contains(body, `"tokenNotKept":true`) || !strings.Contains(body, `"needsConfirmation":true`) {
		t.Error("not said:", body)
	}
	if _, _, code := dialDaemon(t, srv.URL, "127.0.0.1", first); code != http.StatusUnauthorized {
		t.Error("the token given up still answers", code)
	}
	yes()
	next := sent()
	if next == "" || next == first {
		t.Fatal("no new token after trying again")
	}
	if strings.Contains(page(), "tokenNotKept") {
		t.Error("still said after the yes")
	}
}
