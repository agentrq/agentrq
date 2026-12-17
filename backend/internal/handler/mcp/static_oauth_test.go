// Copyright 2026 Contextual, Inc. https://agentrq.com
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
	"reflect"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent"
	"github.com/agentrq/agentrq/backend/internal/handler/oauthconsent/oauthconsenttest"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

const (
	pickA, pickB, pickOther = int64(7_000_001), int64(7_000_002), int64(7_000_003)
	staticHost              = "mcp.agentrq.com"
)

func b62(id int64) string { return monoflake.ID(id).String() }

// pickCrud offers workspaces, and allows those in access.
type pickCrud struct {
	mockCrud
	offered   []entity.ConsentWorkspace
	access    map[int64]bool
	listErr   error
	accessErr error
	listedFor string
}

func (c *pickCrud) ListConsentWorkspaces(_ context.Context, userID string) ([]entity.ConsentWorkspace, error) {
	c.listedFor = userID
	return c.offered, c.listErr
}

func (c *pickCrud) CheckWorkspaceAccess(_ context.Context, id int64, _ string) (bool, error) {
	return c.access[id], c.accessErr
}

func newPickCrud() *pickCrud {
	return &pickCrud{
		offered: []entity.ConsentWorkspace{{ID: pickA, Name: "Docs", Teams: []string{"Acme"}}, {ID: pickB, Name: "Website"}},
		access:  map[int64]bool{pickA: true, pickB: true},
	}
}

var staticTokens = pkceTokens{auth.NewTokenService(auth.TokenConfig{APISecret: "static-test-api", MCPSecret: "static-test-mcp"})}

// staticMux serves both kinds of workspace URL, and CoreMCP's catch-all on
// its host, which must not take the static URL's routes.
func staticMux(tokens auth.TokenService, crud *pickCrud) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle(staticHost+"/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "CoreMCP", http.StatusTeapot)
	}))
	New(Params{TokenSvc: tokens, Crud: crud, CIMD: &fakeCIMD{}, BaseURL: "https://app.agentrq.com", CoreMCPHosts: []string{staticHost}, Mux: mux})
	return mux
}

func staticAuthorize(signedIn bool) *http.Request {
	q := url.Values{"redirect_uri": {"cursor://callback"}, "state": {"s1"}, "code_challenge": {pkceChallenge}, "code_challenge_method": {"S256"}}
	req := httptest.NewRequest(http.MethodGet, "/mcp/workspace/oauth2/authorize?"+q.Encode(), nil)
	req.Host = staticHost
	if signedIn {
		req.AddCookie(&http.Cookie{Name: "at", Value: "valid-auth-cookie"})
	}
	return req
}

// pickedCode is the code a person gets for choosing id.
func pickedCode(t *testing.T, mux http.Handler, id int64) string {
	t.Helper()
	w := oauthconsenttest.AllowWorkspace(mux, staticAuthorize(true), b62(id))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != http.StatusFound || loc.Query().Get("code") == "" {
		t.Fatalf("choosing %s answered %d to %q: %s", b62(id), w.Code, w.Header().Get("Location"), w.Body.String())
	}
	return loc.Query().Get("code")
}

func exchange(mux http.Handler, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Host = staticHost
	if !strings.HasPrefix(path, "/mcp/workspace/") {
		req.Host = "app.agentrq.com" // the core host serves no workspace's own URL
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func codeForm(code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {pkceVerifier}}
}

// granted checks both tokens of an answer are for id, and returns the refresh
// token.
func granted(t *testing.T, w *httptest.ResponseRecorder, id int64) string {
	t.Helper()
	var got struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("token answered %d %q", w.Code, w.Body.String())
	}
	for kind, token := range map[string]string{"access": got.Access, "refresh": got.Refresh} {
		claims, err := staticTokens.ValidateToken(token)
		if err != nil {
			t.Fatalf("the %s token does not verify: %v", kind, err)
		}
		if claims.WorkspaceID != b62(id) || !auth.HasAudience(claims, b62(id)) || !auth.HasAudience(claims, kind) || claims.Subject != monoflake.IDFromBase62("user123").String() {
			t.Errorf("the %s token is for wid %q, %v, %s; want %s", kind, claims.WorkspaceID, claims.Audience, claims.Subject, b62(id))
		}
	}
	return got.Refresh
}

func TestStaticDiscovery(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	for _, host := range []string{staticHost, "localhost:3000"} {
		origin := "http://" + host
		if host == staticHost {
			origin = "https://" + host
		}
		issuer := origin + "/mcp/workspace"
		want := map[string]map[string]any{
			"oauth-protected-resource": {"resource": issuer, "authorization_servers": []any{issuer}},
			"oauth-authorization-server": {
				"issuer":                 issuer,
				"authorization_endpoint": issuer + "/oauth2/authorize",
				"token_endpoint":         issuer + "/oauth2/token",
				"registration_endpoint":  issuer + "/oauth2/register",
			},
		}
		for doc, fields := range want {
			for _, path := range []string{"/.well-known/" + doc + "/mcp/workspace", "/mcp/workspace/.well-known/" + doc} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Host = host
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				var got map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
					t.Fatalf("%s%s answered %d %q", host, path, w.Code, w.Body.String())
				}
				for k, v := range fields {
					if !reflect.DeepEqual(got[k], v) {
						t.Errorf("%s%s has %s %v, want %v", host, path, k, got[k], v)
					}
				}
			}
		}
	}
}

// All a client has is the URL: the 401 leads it to the metadata, and that to
// endpoints which answer, on each host the URL is served on.
func TestStaticChallengeLeadsToTheOAuthEndpoints(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	send := func(method, target, body string) *httptest.ResponseRecorder {
		t.Helper()
		u, err := url.Parse(target)
		if err != nil || u.Host == "" {
			t.Fatalf("not a URL: %q (%v)", target, err)
		}
		req := httptest.NewRequest(method, u.RequestURI(), strings.NewReader(body))
		req.Host = u.Host
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w
	}
	read := func(target string) (doc struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
		Issuer   string   `json:"issuer"`
		Register string   `json:"registration_endpoint"`
		Token    string   `json:"token_endpoint"`
	}) {
		t.Helper()
		if w := send(http.MethodGet, target, ""); json.Unmarshal(w.Body.Bytes(), &doc) != nil {
			t.Fatalf("%s answered %d %q", target, w.Code, w.Body.String())
		}
		return doc
	}
	for _, origin := range []string{"https://" + staticHost, "http://localhost:3000"} {
		endpoint := origin + "/mcp/workspace"
		challenge := send(http.MethodPost, endpoint, initializeBody)
		_, after, _ := strings.Cut(challenge.Header().Get("WWW-Authenticate"), `resource_metadata="`)
		metadataURL, _, _ := strings.Cut(after, `"`)
		if challenge.Code != http.StatusUnauthorized {
			t.Fatalf("%s answered %d without a token, want 401", endpoint, challenge.Code)
		}
		resource := read(metadataURL)
		if resource.Resource != endpoint || len(resource.Servers) != 1 {
			t.Fatalf("%s describes %+v, want %s", metadataURL, resource, endpoint)
		}
		issuer := resource.Servers[0]
		server := read(strings.Replace(issuer, origin, origin+"/.well-known/oauth-authorization-server", 1))
		if server.Issuer != issuer {
			t.Errorf("the issuer is %q, want %q", server.Issuer, issuer)
		}
		if w := send(http.MethodPost, server.Register, `{"client_name":"A client"}`); w.Code != http.StatusCreated {
			t.Errorf("registering at %s answered %d %s", server.Register, w.Code, w.Body)
		}
		if w := send(http.MethodPost, server.Token, ""); !strings.Contains(w.Body.String(), "unsupported_grant_type") {
			t.Errorf("%s answered %d %s", server.Token, w.Code, w.Body)
		}
	}
}

func TestStaticIdentityNamesItsMetadata(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/mcp/workspace", nil)
	req.Host = staticHost
	if got, want := staticIdentity(req).prmURL, "https://"+staticHost+"/.well-known/oauth-protected-resource/mcp/workspace"; got != want {
		t.Errorf("the metadata is at %q, want %q", got, want)
	}
}

func TestStaticRegister(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	req := httptest.NewRequest(http.MethodPost, "/mcp/workspace/oauth2/register", strings.NewReader(`{"client_name":"Claude Code","redirect_uris":["http://localhost/callback"]}`))
	req.Host = staticHost
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("registering answered %d: %s", w.Code, w.Body.String())
	}
}

func TestStaticSignedOutComesBackAfterSigningIn(t *testing.T) {
	req := staticAuthorize(false)
	want := "https://" + staticHost + req.URL.String()
	if got := signedOutReturn(t, staticMux(staticTokens, newPickCrud()), req); got != want {
		t.Errorf("return URL %q, want %q", got, want)
	}
}

func TestStaticConsentOffersThePersonsWorkspaces(t *testing.T) {
	crud := newPickCrud()
	w := httptest.NewRecorder()
	staticMux(staticTokens, crud).ServeHTTP(w, staticAuthorize(true))
	body := w.Body.String()
	for _, want := range []string{`value="` + b62(pickA) + `"`, "Docs", "Acme", `value="` + b62(pickB) + `"`, "Website", "Work as the agent of the workspace you choose"} {
		if !strings.Contains(body, want) {
			t.Errorf("the consent page does not show %q", want)
		}
	}
	if crud.listedFor != monoflake.IDFromBase62("user123").String() {
		t.Errorf("listed the workspaces of %q", crud.listedFor)
	}
}

// The whole flow, for each of two workspaces: the one chosen is the one in
// the code, the tokens, and the tokens a refresh returns.
func TestStaticPickIsCarriedThroughToARefresh(t *testing.T) {
	for _, id := range []int64{pickA, pickB} {
		crud := newPickCrud()
		mux := staticMux(staticTokens, crud)

		code := pickedCode(t, mux, id)
		claims, err := staticTokens.ValidateToken(code)
		if err != nil || claims.WorkspaceID != b62(id) {
			t.Fatalf("the code is for %+v (%v), want %s", claims, err, b62(id))
		}
		if len(crud.consents) != 1 || crud.consents[0] != (entity.RecordOAuthConsentRequest{UserID: monoflake.IDFromBase62("user123").Int64(), WorkspaceID: id, Allowed: true}) {
			t.Errorf("recorded %+v", crud.consents)
		}

		refresh := granted(t, exchange(mux, "/mcp/workspace/oauth2/token", codeForm(code)), id)
		granted(t, exchange(mux, "/mcp/workspace/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}), id)
	}
}

func TestStaticDenyNamesNoWorkspace(t *testing.T) {
	crud := newPickCrud()
	w := oauthconsenttest.Deny(staticMux(staticTokens, crud), staticAuthorize(true))
	if !strings.Contains(w.Header().Get("Location"), "error=access_denied") {
		t.Errorf("Deny answered %d to %q", w.Code, w.Header().Get("Location"))
	}
	if len(crud.consents) != 1 || crud.consents[0].Allowed || crud.consents[0].WorkspaceID != 0 {
		t.Errorf("recorded %+v", crud.consents)
	}
}

// A tampered form: access alone does not make a workspace one that was
// offered, nor does being offered stand in for access.
func TestStaticTamperedPickIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		pick    string
		access  map[int64]bool
		failure error
		want    int
	}{
		"not offered":                  {b62(pickOther), map[int64]bool{pickOther: true}, nil, http.StatusBadRequest},
		"an archived one, still owned": {b62(pickOther), map[int64]bool{pickA: true, pickOther: true}, nil, http.StatusBadRequest},
		"none":                         {"", map[int64]bool{0: true}, nil, http.StatusBadRequest},
		"offered, access since lost":   {b62(pickA), map[int64]bool{pickB: true}, nil, http.StatusForbidden},
		"offered, access unknown":      {b62(pickA), map[int64]bool{pickA: true}, errors.New("database down"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			crud := newPickCrud()
			crud.access, crud.accessErr = tc.access, tc.failure
			w := oauthconsenttest.AllowWorkspace(staticMux(staticTokens, crud), staticAuthorize(true), tc.pick)
			if w.Code != tc.want || w.Header().Get("Location") != "" {
				t.Errorf("answered %d to %q, want %d and no redirect", w.Code, w.Header().Get("Location"), tc.want)
			}
			if len(crud.consents) != 0 {
				t.Errorf("recorded %+v", crud.consents)
			}
		})
	}
}

// An approval given on one page is no good on the other kind.
func TestStaticApprovalIsNotAWorkspacePagesApproval(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	static := staticAuthorize(true)
	own := staticAuthorize(true)
	static.Host, own.Host = "app.agentrq.com", "app.agentrq.com"
	own.URL.Path = "/mcp/" + b62(pickA) + "/oauth2/authorize"
	for name, pages := range map[string][2]*http.Request{"static to own": {static, own}, "own to static": {own, static}} {
		page := httptest.NewRecorder()
		mux.ServeHTTP(page, pages[0])
		token := oauthconsenttest.Token(page.Body.String())
		if token == "" {
			t.Fatalf("%s: no consent page: %d", name, page.Code)
		}
		w := oauthconsenttest.Post(mux, pages[1], url.Values{"consent": {token}, "decision": {"allow"}, "workspace": {b62(pickA)}})
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: answered %d, want 400", name, w.Code)
		}
	}
}

// The approval names the page it was given on, which is no workspace's.
func TestStaticApprovalNamesTheStaticURL(t *testing.T) {
	page := httptest.NewRecorder()
	staticMux(staticTokens, newPickCrud()).ServeHTTP(page, staticAuthorize(true))
	consent := auth.OAuthConsent{Resource: "mcp/workspace", RedirectURI: "cursor://callback", State: "s1"}
	if err := staticTokens.ValidateOAuthConsentToken(oauthconsenttest.Token(page.Body.String()), monoflake.IDFromBase62("user123").String(), consent); err != nil {
		t.Errorf("the approval is not for %+v: %v", consent, err)
	}
}

// A request that will be refused is refused before the person signs in for it.
func TestStaticBadRequestIsRefusedBeforeSigningIn(t *testing.T) {
	for param, value := range map[string]string{"redirect_uri": "javascript:alert(1)", "code_challenge_method": "plain"} {
		req := staticAuthorize(false)
		q := req.URL.Query()
		q.Set(param, value)
		req.URL.RawQuery = q.Encode()
		w := httptest.NewRecorder()
		staticMux(staticTokens, newPickCrud()).ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" {
			t.Errorf("%s=%s answered %d to %q, want 400", param, value, w.Code, w.Header().Get("Location"))
		}
	}
}

func TestStaticConsentReportsAFailedListing(t *testing.T) {
	crud := newPickCrud()
	crud.listErr = errors.New("database down")
	w := httptest.NewRecorder()
	staticMux(staticTokens, crud).ServeHTTP(w, staticAuthorize(true))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "database down") {
		t.Errorf("answered %d %q", w.Code, w.Body.String())
	}
}

// Whatever the request names beside it, a token is redeemed for its own
// workspace.
func TestStaticExchangeCannotSwitchWorkspace(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	other := url.Values{
		"workspace": {b62(pickB)}, "workspaceId": {b62(pickB)}, "wid": {b62(pickB)}, "audience": {b62(pickB)},
		"scope": {b62(pickB)}, "resource": {"https://" + staticHost + "/mcp/" + b62(pickB)},
	}
	with := func(form url.Values) url.Values {
		for k, v := range other {
			form[k] = v
		}
		return form
	}
	path := "/mcp/workspace/oauth2/token?" + other.Encode()
	refresh := granted(t, exchange(mux, path, with(codeForm(pickedCode(t, mux, pickA)))), pickA)
	granted(t, exchange(mux, path, with(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})), pickA)
}

// A workspace's own token endpoint redeems only that workspace's grants.
func TestTokenEndpointRefusesAnotherWorkspacesGrant(t *testing.T) {
	mux := staticMux(staticTokens, newPickCrud())
	code := pickedCode(t, mux, pickA)
	refresh := granted(t, exchange(mux, "/mcp/"+b62(pickA)+"/oauth2/token", codeForm(code)), pickA)

	for name, form := range map[string]url.Values{
		"code":    codeForm(pickedCode(t, mux, pickA)),
		"refresh": {"grant_type": {"refresh_token"}, "refresh_token": {refresh}},
	} {
		if w := exchange(mux, "/mcp/"+b62(pickB)+"/oauth2/token", form); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_grant") {
			t.Errorf("%s: answered %d %q, want 401 invalid_grant", name, w.Code, w.Body.String())
		}
	}
}

// A code is spent by its first redemption, at either URL, and only by one that
// would work.
func TestWorkspaceCodeIsRedeemedOnce(t *testing.T) {
	crud := newPickCrud()
	mux := staticMux(staticTokens, crud)
	form := codeForm(pickedCode(t, mux, pickA))
	static, own, other := "/mcp/workspace/oauth2/token", "/mcp/"+b62(pickA)+"/oauth2/token", "/mcp/"+b62(pickB)+"/oauth2/token"

	if w := exchange(mux, other, form); w.Code != http.StatusUnauthorized {
		t.Errorf("another workspace's URL answered %d, want 401", w.Code)
	}
	crud.redeemErr = errors.New("database down")
	if w := exchange(mux, static, form); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "server_error") {
		t.Errorf("a failed redemption answered %d %q, want 500 server_error", w.Code, w.Body)
	}
	crud.redeemErr = nil
	refresh := granted(t, exchange(mux, static, form), pickA)
	for _, path := range []string{static, own} {
		if w := exchange(mux, path, form); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_grant") {
			t.Errorf("%s: a spent code answered %d %q, want 401 invalid_grant", path, w.Code, w.Body)
		}
	}
	again := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}
	granted(t, exchange(mux, static, again), pickA)
	granted(t, exchange(mux, static, again), pickA)
}

// A supervisor's grant is for the account; here it would become a workspace
// token that lasts a year.
func TestStaticTokenRefusesASupervisorsGrant(t *testing.T) {
	crud := newPickCrud()
	crud.access[0] = true // refused for naming no workspace, not for access
	mux := staticMux(staticTokens, crud)
	refresh, err := staticTokens.CreateSupervisorToken("user123", auth.SupervisorResource, "refresh")
	if err != nil {
		t.Fatal(err)
	}
	code, err := staticTokens.CreateOAuthCodeToken("user123", auth.SupervisorResource, pkceChallenge)
	if err != nil {
		t.Fatal(err)
	}
	for name, form := range map[string]url.Values{
		"code":    codeForm(code),
		"refresh": {"grant_type": {"refresh_token"}, "refresh_token": {refresh}},
	} {
		if w := exchange(mux, "/mcp/workspace/oauth2/token", form); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: answered %d %q, want 401", name, w.Code, w.Body.String())
		}
	}
}

// A lost workspace ends the grant, so the client signs in again; a failed
// check does not.
func TestStaticRefreshChecksAccess(t *testing.T) {
	crud := newPickCrud()
	mux := staticMux(staticTokens, crud)
	refresh := granted(t, exchange(mux, "/mcp/workspace/oauth2/token", codeForm(pickedCode(t, mux, pickA))), pickA)
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}

	crud.access[pickA] = false
	if w := exchange(mux, "/mcp/workspace/oauth2/token", form); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_grant") {
		t.Errorf("without access answered %d %q, want 401 invalid_grant", w.Code, w.Body.String())
	}
	crud.access[pickA], crud.accessErr = true, errors.New("database down")
	if w := exchange(mux, "/mcp/workspace/oauth2/token", form); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "server_error") {
		t.Errorf("with the check failing answered %d %q, want 500 server_error", w.Code, w.Body.String())
	}
}

func TestConsentWorkspacesShowsNamesThatTellThemApart(t *testing.T) {
	got := consentWorkspaces([]entity.ConsentWorkspace{
		{ID: pickA, Name: "Docs", Teams: []string{"Acme", "Beta\u202e"}},
		{ID: pickB, Name: " docs "},
		{ID: pickOther, Name: "Approved by\nyour admin"},
		{ID: pickOther + 1},
		{ID: pickOther + 2, Name: strings.Repeat("ü", 90)},
		{ID: pickOther + 3, Name: "\u0645\u06cc\u200c\u062e \U0001f469\u200d\U0001f4bb"},
		{ID: pickOther + 4, Name: "evil\u202ename"},
	})
	want := []oauthconsent.Workspace{
		{ID: b62(pickA), Name: "Docs", Teams: "Acme, a team", ShowID: true},
		{ID: b62(pickB), Name: "docs", ShowID: true},
		{ID: b62(pickOther), Name: "Workspace " + b62(pickOther)},
		{ID: b62(pickOther + 1), Name: "Workspace " + b62(pickOther+1)},
		{ID: b62(pickOther + 2), Name: strings.Repeat("ü", 79) + "…"},
		{ID: b62(pickOther + 3), Name: "\u0645\u06cc\u062e \U0001f469\U0001f4bb"},
		{ID: b62(pickOther + 4), Name: "Workspace " + b62(pickOther+4)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shows %+v, want %+v", got, want)
	}
}
