// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

const (
	appRedirect = "https://dashboard.example.com/callback"
	appHost     = "app.agentrq.com"
)

// keptApps keeps what was allowed, and answers as it is told to.
type keptApps struct {
	grant     addon.AppGrant
	redeemed  addon.AppRedemption
	refreshed [2]string
	err       error
}

func (k *keptApps) apps() *addon.Apps {
	tokens := addon.AppTokens{UserID: 3, AppID: 9, Access: "arq_app_a", Refresh: "r", ExpiresIn: 3600, Scopes: []string{"task:read", "task:create"}}
	return &addon.Apps{
		Actions: []addon.AppActionGroup{
			{Name: "Tasks", Actions: []addon.AppAction{{Scope: "task:read", Label: "See tasks"}, {Scope: "task:create", Label: "Create tasks", Warning: "Agents start."}}},
			{Name: "Docs", Account: true, Actions: []addon.AppAction{{Scope: "doc:read", Label: "See docs"}}},
		},
		Allow: func(_ context.Context, g addon.AppGrant) (string, error) { k.grant = g; return "code-1", k.err },
		Redeem: func(_ context.Context, r addon.AppRedemption) (addon.AppTokens, error) {
			k.redeemed = r
			return tokens, k.err
		},
		Refresh: func(_ context.Context, token, client string) (addon.AppTokens, error) {
			k.refreshed = [2]string{token, client}
			return tokens, k.err
		},
	}
}

func apiMux(k *keptApps, crud *pickCrud, who auth.Authenticator) *http.ServeMux {
	mux := http.NewServeMux()
	p := Params{TokenSvc: staticTokens, Crud: crud, CIMD: &fakeCIMD{}, Authn: who, BaseURL: "https://" + appHost, CoreMCPHosts: []string{staticHost}, Mux: mux}
	if k != nil {
		p.Apps = k.apps()
	}
	New(p)
	return mux
}

func apiGet(mux http.Handler, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = appHost
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// registered is a client_id of an app called name.
func registered(t *testing.T, mux http.Handler, name string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, apiPath+"/oauth2/register", strings.NewReader(`{"client_name":"`+name+`","redirect_uris":["`+appRedirect+`"]}`))
	r.Host = appHost
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var got struct {
		ID string `json:"client_id"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID == "" {
		t.Fatalf("registering answered %d %s", w.Code, w.Body)
	}
	return got.ID
}

func apiAuthorize(q url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodGet, apiPath+"/oauth2/authorize?"+q.Encode(), nil)
	r.Host = appHost
	r.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})
	return r
}

func appQuery(client, scope string) url.Values {
	return url.Values{"client_id": {client}, "redirect_uri": {appRedirect}, "state": {"s1"}, "scope": {scope}, "code_challenge": {pkceChallenge}, "code_challenge_method": {"S256"}}
}

func TestTheAPIsOAuthIsThereOnlyWithApps(t *testing.T) {
	without := apiMux(nil, newPickCrud(), nil)
	with := apiMux(&keptApps{}, newPickCrud(), nil)
	for _, path := range []string{"/.well-known/oauth-protected-resource/api/v1", "/.well-known/oauth-authorization-server/api/v1"} {
		if w := apiGet(without, path); w.Code != http.StatusNotFound {
			t.Errorf("without apps %s answered %d", path, w.Code)
		}
		w := apiGet(with, path)
		var got map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s answered %d %s", path, w.Code, w.Body)
		}
		if s, _ := json.Marshal(got["scopes_supported"]); string(s) != `["task:read","task:create","doc:read"]` {
			t.Errorf("%s offers %s", path, s)
		}
		want := map[string]string{"issuer": "https://app.agentrq.com/api/v1", "token_endpoint": "https://app.agentrq.com/api/v1/oauth2/token"}
		if strings.Contains(path, "resource") {
			want = map[string]string{"resource": "https://app.agentrq.com/api/v1"}
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: %s = %v, want %s", path, k, got[k], v)
			}
		}
	}
}

func TestAnAppIsAllowedWhatThePersonChose(t *testing.T) {
	k, crud := &keptApps{}, newPickCrud()
	mux := apiMux(k, crud, nil)
	client := registered(t, mux, "Dashboard")
	post := func(get *http.Request, form url.Values) *httptest.ResponseRecorder {
		page := httptest.NewRecorder()
		mux.ServeHTTP(page, get)
		if page.Code != http.StatusOK {
			t.Fatalf("no page: %d %s", page.Code, page.Body)
		}
		form.Set("consent", oauthconsenttest.Token(page.Body.String()))
		form.Set("decision", "allow")
		return oauthconsenttest.Post(mux, get, form)
	}

	w := post(apiAuthorize(appQuery(client, "task:read")), url.Values{"action": {"task:read"}, "workspace": {b62(pickB)}})
	loc, _ := url.Parse(w.Header().Get("Location"))
	if w.Code != http.StatusFound || loc.Query().Get("code") != "code-1" || loc.Query().Get("state") != "s1" {
		t.Fatalf("allowing answered %d to %s: %s", w.Code, loc, w.Body)
	}
	g := k.grant
	if g.ClientID != client || g.ClientName != "Dashboard" || g.Host != "dashboard.example.com" || g.RedirectURI != appRedirect || g.CodeChallenge != pkceChallenge ||
		!slices.Equal(g.Scopes, []string{"task:read"}) || !slices.Equal(g.WorkspaceIDs, []int64{pickB}) || b62(g.UserID) != crud.listedFor || g.AccountID != g.UserID {
		t.Errorf("kept %+v", g)
	}

	// Not kept is not allowed.
	k.err = errors.New("down")
	if w := post(apiAuthorize(appQuery(client, "")), url.Values{"action": {"doc:read"}}); w.Code != http.StatusInternalServerError {
		t.Errorf("one not kept answered %d", w.Code)
	}
	k.err = nil
	post(apiAuthorize(appQuery(registered(t, mux, ""), "")), url.Values{"action": {"doc:read"}})
	if k.grant.ClientName != "An unnamed app" || k.grant.WorkspaceIDs != nil {
		t.Errorf("an unnamed one is kept as %+v", k.grant)
	}
}

// The page opens with what the app asked for ticked, and nothing else offered.
func TestThePageOffersWhatTheAppAsksFor(t *testing.T) {
	all := (&keptApps{}).apps().Actions
	for scope, want := range map[string]string{
		"":                    "Tasks:task:read,task:create; Docs!:doc:read; ",
		"openid":              "Tasks:task:read,task:create; Docs!:doc:read; ",
		"task:create openid":  "Tasks:task:create*; ",
		"doc:read  task:read": "Tasks:task:read*; Docs!:doc:read*; ",
	} {
		var got strings.Builder
		for _, g := range askedActions(all, scope) {
			got.WriteString(g.Name)
			if g.Account {
				got.WriteString("!")
			}
			sep := ":"
			for _, a := range g.Actions {
				got.WriteString(sep + a.Value)
				if a.Checked {
					got.WriteString("*")
				}
				sep = ","
			}
			got.WriteString("; ")
		}
		if got.String() != want {
			t.Errorf("for %q: %s, want %s", scope, got.String(), want)
		}
	}
}

// rootOnly has root signed in.
type rootOnly struct{ auth.Authenticator }

func (rootOnly) Authenticate(context.Context, string) (auth.Identity, error) {
	return auth.Identity{PersonID: b62(rootaccount.ID), Email: rootaccount.Email}, nil
}

func TestWhoMayNotConnectToTheAPI(t *testing.T) {
	crud := newPickCrud()
	mux := apiMux(&keptApps{}, crud, nil)
	client := registered(t, mux, "Dashboard")
	code := func(mux http.Handler, q url.Values) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, apiAuthorize(q))
		return w.Code
	}
	if got := code(mux, url.Values{"redirect_uri": {"cursor://callback"}, "code_challenge": {pkceChallenge}, "code_challenge_method": {"S256"}}); got != http.StatusBadRequest {
		t.Errorf("an unregistered client answered %d", got)
	}
	q := appQuery(client, "")
	q.Del("code_challenge")
	q.Del("code_challenge_method")
	if got := code(mux, q); got != http.StatusBadRequest {
		t.Errorf("no PKCE answered %d", got)
	}
	q = appQuery(client, "")
	q.Set("redirect_uri", "https://elsewhere.example.com/")
	if got := code(mux, q); got != http.StatusBadRequest {
		t.Errorf("another redirect_uri answered %d", got)
	}
	if got := code(apiMux(&keptApps{}, crud, rootOnly{}), appQuery(client, "")); got != http.StatusForbidden {
		t.Errorf("root answered %d", got)
	}
	crud.listErr = errors.New("down")
	if got := code(mux, appQuery(client, "")); got != http.StatusInternalServerError {
		t.Errorf("workspaces not listed answered %d", got)
	}
}

func TestTheAPIsTokens(t *testing.T) {
	k := &keptApps{}
	mux := apiMux(k, newPickCrud(), nil)
	code := url.Values{"grant_type": {"authorization_code"}, "code": {"c"}, "client_id": {"cl"}, "redirect_uri": {appRedirect}, "code_verifier": {pkceVerifier}}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"old"}, "client_id": {"cl"}}
	noVerifier := url.Values{"grant_type": {"authorization_code"}, "code": {"c"}}
	for name, tc := range map[string]struct {
		form url.Values
		err  error
		code int
		want string
	}{
		"a code":              {code, nil, 200, `{"access_token":"arq_app_a","expires_in":3600,"refresh_token":"r","scope":"task:read task:create","token_type":"Bearer"}`},
		"a refresh":           {refresh, nil, 200, `{"access_token":"arq_app_a","expires_in":3600,"refresh_token":"r","scope":"task:read task:create","token_type":"Bearer"}`},
		"no verifier":         {noVerifier, nil, 400, `{"error":"invalid_grant"}`},
		"one that is used":    {code, addon.ErrAppRefused, 400, `{"error":"invalid_grant"}`},
		"no answer":           {refresh, errors.New("down"), 503, `{"error":"temporarily_unavailable"}`},
		"another grant type":  {url.Values{"grant_type": {"password"}}, nil, 400, `{"error":"unsupported_grant_type"}`},
		"more than a request": {url.Values{"grant_type": {strings.Repeat("x", 65<<10)}}, nil, 400, `{"error":"invalid_request"}`},
	} {
		k.err = tc.err
		w := exchange(mux, apiPath+"/oauth2/token", tc.form)
		if w.Code != tc.code || strings.TrimSpace(w.Body.String()) != tc.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s, want %d %s", name, w.Code, w.Body, tc.code, tc.want)
		}
	}
	if (k.redeemed != addon.AppRedemption{Code: "c", ClientID: "cl", RedirectURI: appRedirect, Challenge: pkceChallenge}) || k.refreshed != [2]string{"old", "cl"} {
		t.Errorf("asked about %+v and %v", k.redeemed, k.refreshed)
	}
	if w := apiGet(mux, apiPath+"/oauth2/token"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a GET answered %d", w.Code)
	}
}

func TestRedirectHost(t *testing.T) {
	for uri, want := range map[string]string{appRedirect: "dashboard.example.com", "cursor:/callback": "cursor", "http://[::1": ""} {
		if got := redirectHost(uri); got != want {
			t.Errorf("redirectHost(%q) = %q, want %q", uri, got, want)
		}
	}
}
