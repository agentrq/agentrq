// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
)

const (
	appVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	appBack     = "https://dashboard.example.com/callback"
	shop        = 4200201 // a workspace the app is not let into
	shopFork    = 4200202
	apiFork     = 4200203
)

var appToken = addon.NewAppToken(alice, "test")

// letIn is an add-on's side of Apps, holding one grant.
type letIn struct {
	mu    sync.Mutex
	grant addon.AppGrant
	ended bool
}

func (l *letIn) apps() *addon.Apps {
	tokens := func(g addon.AppGrant) addon.AppTokens {
		return addon.AppTokens{UserID: g.UserID, AppID: 9, Access: appToken, Refresh: "r", ExpiresIn: 60, Scopes: g.Scopes}
	}
	return &addon.Apps{
		Actions: []addon.AppActionGroup{{Name: "Tasks", Actions: []addon.AppAction{{Scope: "task:create", Label: "Create tasks"}}}},
		Allow: func(_ context.Context, g addon.AppGrant) (string, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.grant = g
			return "c0de", nil
		},
		Redeem: func(_ context.Context, r addon.AppRedemption) (addon.AppTokens, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			if r.Code != "c0de" || r.ClientID != l.grant.ClientID || r.RedirectURI != l.grant.RedirectURI || r.Challenge != l.grant.CodeChallenge {
				return addon.AppTokens{}, addon.ErrAppRefused
			}
			return tokens(l.grant), nil
		},
		Refresh: func(context.Context, string, string) (addon.AppTokens, error) {
			return addon.AppTokens{}, addon.ErrAppRefused
		},
		Authenticate: func(_ context.Context, token string) (addon.App, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			if token != appToken || l.ended {
				return addon.App{}, addon.ErrNotSignedIn
			}
			return addon.App{ID: 9, UserID: l.grant.UserID, AccountID: l.grant.AccountID, Scopes: l.grant.Scopes, WorkspaceIDs: l.grant.WorkspaceIDs}, nil
		},
	}
}

func (s *Server) asApp(method, path, body string) (int, string) {
	return s.send(method, "/api/v1"+path, body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+appToken) })
}

// letAppIn lets an app into the workspace api as Alice does in her browser, and
// answers its token.
func (s *Server) letAppIn() string {
	s.t.Helper()
	var client struct {
		ID string `json:"client_id"`
	}
	code, body := s.send(http.MethodPost, "/api/v1/oauth2/register", `{"client_name":"Dashboard","redirect_uris":["`+appBack+`"]}`, func(*http.Request) {})
	if json.Unmarshal([]byte(body), &client) != nil || client.ID == "" {
		s.t.Fatalf("registering: %d %s", code, body)
	}
	q := url.Values{"client_id": {client.ID}, "redirect_uri": {appBack}, "scope": {"task:create"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "code_challenge_method": {"S256"}}
	get := httptest.NewRequest(http.MethodGet, Origin+"/api/v1/oauth2/authorize?"+q.Encode(), nil)
	s.SignIn(get, alice)
	page := httptest.NewRecorder()
	s.ServeHTTP(page, get)
	w := oauthconsenttest.Post(s, get, url.Values{"consent": {oauthconsenttest.Token(page.Body.String())}, "decision": {"allow"}, "action": {"task:create"}, "workspace": {b62(api)}})
	back, _ := url.Parse(w.Header().Get("Location"))
	if back.Query().Get("code") == "" {
		s.t.Fatalf("allowing: %d %s, after %d", w.Code, w.Body, page.Code)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {client.ID}, "redirect_uri": {appBack}, "code_verifier": {appVerifier}}
	r := httptest.NewRequest(http.MethodPost, Origin+"/api/v1/oauth2/token", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var got struct {
		Token string `json:"access_token"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Token == "" {
		s.t.Fatalf("the code's tokens: %d %s", w.Code, w.Body)
	}
	return got.Token
}

// startApps starts a server whose add-ons let apps in, each of whose requests
// g decides.
func startApps(t *testing.T, l *letIn, g *gate) *Server {
	t.Helper()
	in := &signer{email: "alice@example.com", apps: l.apps()}
	adds := keeping(in.addOn())
	if g != nil {
		adds = append(adds, g.addOn())
	}
	s := Start(t, Options{AddOns: adds})
	s.AddUser(alice, "Alice")
	for id, name := range map[int64]string{api: "api", shop: "shop", shopFork: "shop fork", apiFork: "api fork"} {
		s.AddWorkspace(id, alice, name)
	}
	s.must(s.db.Exec("UPDATE workspaces SET fork_of_id = ? WHERE id = ?", shop, shopFork).Error)
	s.must(s.db.Exec("UPDATE workspaces SET fork_of_id = ? WHERE id = ?", api, apiFork).Error)
	return s
}

func TestAnAppUsesTheAPIAsThePerson(t *testing.T) {
	l, g := &letIn{}, &gate{}
	s := startApps(t, l, g)
	if s.letAppIn() != appToken {
		t.Fatal("not the add-on's token")
	}
	g.refuse(func(r addon.AuthzRequest) bool { return r.App != nil && r.ObjectID == shop }, nil)

	// Every request is asked about with the app, reading who it is for too.
	tasks := "/workspaces/" + b62(api) + "/tasks"
	code, body := s.asApp(http.MethodPost, tasks, `{"task":{"createdBy":"human","assignee":"human","title":"from an app"}}`)
	if code != http.StatusCreated {
		t.Fatalf("making a task: %d %s", code, body)
	}
	var made struct{ Task struct{ ID string } }
	_ = json.Unmarshal([]byte(body), &made)
	if code, _ := s.asApp(http.MethodGet, "/auth/user", ""); code != http.StatusOK {
		t.Errorf("who it is for: %d", code)
	}
	asked := g.questions()
	if len(asked) != 2 || asked[0].Scope != "task:create" || asked[0].ObjectID != api || asked[1].Scope != "auth_user:read" {
		t.Fatalf("asked %+v", asked)
	}
	for _, r := range asked {
		if r.App == nil || r.App.ID != 9 || !slices.Equal(r.App.WorkspaceIDs, []int64{api}) || r.UserID != alice {
			t.Errorf("asked about %+v", r)
		}
	}
	if log := s.rawLog(); !strings.Contains(log, `"app_id":"`+b62(9)+`"`) {
		t.Error("the audit log does not name the app")
	}

	// A list holds its workspaces and their forks alone.
	_, list := s.asApp(http.MethodGet, "/workspaces", "")
	var got struct{ Workspaces []struct{ ID string } }
	_ = json.Unmarshal([]byte(list), &got)
	ids := []string{}
	for _, w := range got.Workspaces {
		ids = append(ids, w.ID)
	}
	slices.Sort(ids)
	want := []string{b62(api), b62(apiFork)}
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Errorf("it sees the workspaces %v, want %v", ids, want)
	}

	// It links a task to nothing its path does not name.
	other, _ := s.taskWithFile(alice, shop)
	otherID := other[strings.LastIndex(other, "/")+1:]
	for _, link := range []string{`"task":{"createdBy":"human","assignee":"human","title":"t"},"blockerTaskIds":["` + otherID + `"]`,
		`"task":{"createdBy":"human","assignee":"human","title":"t","eventId":"` + otherID + `"}`, `"task":{"createdBy":"human","assignee":"human","title":"t","workflowId":"` + otherID + `"}`, `"task":{"createdBy":"human","assignee":"human","title":"t"},"panoDocId":"` + otherID + `"`} {
		if code, body := s.asApp(http.MethodPost, tasks, "{"+link+"}"); code != http.StatusForbidden {
			t.Errorf("a task with %s: %d %s", link, code, body)
		}
	}
	if code, _ := s.asApp(http.MethodPatch, tasks+"/"+made.Task.ID+"/blockers", `{"addTaskIds":["`+otherID+`"]}`); code != http.StatusForbidden {
		t.Errorf("blocking a task: %d", code)
	}
	// Nor does it see what the person linked in a workspace it is not in.
	if code, body := s.Call(alice, http.MethodPatch, tasks+"/"+made.Task.ID+"/blockers", `{"addTaskIds":["`+otherID+`"]}`); code != http.StatusOK {
		t.Fatalf("the person blocking it: %d %s", code, body)
	}
	if _, body := s.Call(alice, http.MethodGet, tasks+"/"+made.Task.ID, ""); !strings.Contains(body, otherID) {
		t.Errorf("the person does not see the link: %s", body)
	}
	if code, body := s.asApp(http.MethodGet, tasks+"/"+made.Task.ID, ""); code != http.StatusOK || strings.Contains(body, otherID) {
		t.Errorf("reading it: %d %s", code, body)
	}

	// A no is a no, and ended access ends at once.
	g.refuse(func(r addon.AuthzRequest) bool { return r.App != nil }, nil)
	if code, _ := s.asApp(http.MethodGet, "/auth/user", ""); code != http.StatusForbidden {
		t.Errorf("refused, it is answered %d", code)
	}
	if code, _ := s.Call(alice, http.MethodGet, "/auth/user", ""); code != http.StatusOK {
		t.Errorf("the person is answered %d", code)
	}
	l.mu.Lock()
	l.ended = true
	l.mu.Unlock()
	r := httptest.NewRequest(http.MethodGet, Origin+"/api/v1/auth/user", nil)
	s.SignIn(r, alice) // a cookie beside it does not count
	r.Header.Set("Authorization", "bearer "+appToken)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/api/v1") {
		t.Errorf("once ended: %d %v", w.Code, w.Header())
	}
}

// Nothing would hold an app to what it was allowed, so none gets in.
func TestNoAppGetsInWithNobodyToDecide(t *testing.T) {
	s := startApps(t, &letIn{}, nil)
	if code, _ := s.asApp(http.MethodGet, "/workspaces", ""); code != http.StatusUnauthorized {
		t.Errorf("an app's token is answered %d", code)
	}
	if code, _ := s.send(http.MethodPost, "/api/v1/oauth2/token", "", func(*http.Request) {}); code != http.StatusUnauthorized {
		t.Errorf("the token endpoint is answered %d", code)
	}
}
