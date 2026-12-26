// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/appadmin"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
)

// fakeAppAdmins has one admin, 7, active until it is deleted.
type fakeAppAdmins struct {
	appadmin.Controller
	deleted  bool
	signInID int64
	off      bool
	err      error
	signIn   error
	saved    *entity.UpdateAdminOIDCRequest
	callback string
}

func (f *fakeAppAdmins) List(context.Context) ([]entity.AppAdmin, error) {
	return []entity.AppAdmin{{ID: 7, Email: "ada@example.com", CreatedAt: time.Unix(0, 0).UTC()}}, f.err
}

func (f *fakeAppAdmins) Create(_ context.Context, rq entity.CreateAppAdminRequest) (*entity.AppAdmin, error) {
	if rq.Email == "taken@example.com" {
		return nil, &entity.AppAdminError{Message: "taken", Conflict: true}
	}
	if rq.Email == "" {
		return nil, &entity.AppAdminError{Message: "no email"}
	}
	return &entity.AppAdmin{ID: 8, Email: rq.Email}, f.err
}

func (f *fakeAppAdmins) Delete(_ context.Context, rq entity.DeleteAppAdminRequest) error {
	if rq.ID != 7 {
		return entity.ErrNotFound
	}
	f.deleted = true
	return nil
}

func (f *fakeAppAdmins) Active(_ context.Context, s entity.AdminSession) (bool, error) {
	return s.ID == 7 && s.SignInID == f.signInID && !f.deleted, f.err
}

func (f *fakeAppAdmins) OIDC(context.Context) (*entity.AdminOIDC, error) {
	return &entity.AdminOIDC{Enabled: !f.off, Name: "Okta", Issuer: "https://id.example", ClientID: "cid", HasClientSecret: true, Scopes: "openid email", Icon: "data:image/png;base64,AA=="}, f.err
}

func (f *fakeAppAdmins) UpdateOIDC(_ context.Context, rq entity.UpdateAdminOIDCRequest) (*entity.AdminOIDC, error) {
	f.saved = &rq
	return &entity.AdminOIDC{Enabled: rq.Enabled, Name: rq.Name}, f.err
}

func (f *fakeAppAdmins) SignInURL(_ context.Context, state, callback string) (string, error) {
	if f.off {
		return "", entity.ErrAdminOIDCOff
	}
	f.callback = callback
	return "https://id.example/authorize?state=" + url.QueryEscape(state), f.err
}

func (f *fakeAppAdmins) SignIn(_ context.Context, rq entity.AdminSignInRequest) (entity.AdminSession, error) {
	if rq.Code != "good" {
		return entity.AdminSession{}, errors.New("bad code")
	}
	return entity.AdminSession{ID: 7, SignInID: f.signInID}, f.signIn
}

func appAdminsApp(f *fakeAppAdmins) (*fiber.App, *handler) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", hooks: &fakeHooks{}, basePath: "/base", appAdmins: f, deployment: hosts.Deployment{BaseURL: "https://app.example/base"},
		tokenSvc: auth.NewTokenService(auth.TokenConfig{APISecret: "a", MCPSecret: "b"})}
	h.registerAdminRoutes(app)
	return app, h
}

func bearer(h *handler, id int64) map[string]string {
	return map[string]string{"Authorization": "Bearer " + h.adminToken(entity.AdminSession{ID: id}, time.Now().Add(time.Minute))}
}

func TestAdminSessionSaysWhoIsSignedIn(t *testing.T) {
	app, h := appAdminsApp(&fakeAppAdmins{})
	for id, want := range map[int64]string{
		entity.SuperAdminID: `{"id":"00000000001","role":"sys_superadmin"}`,
		7:                   `{"id":"00000000007","role":"sys_admin"}`,
	} {
		if resp, body := adminRequest(t, app, http.MethodGet, "/admin/v1/session", "", bearer(h, id)); resp.StatusCode != 200 || body != want {
			t.Errorf("%d: answered %d %s, want %s", id, resp.StatusCode, body, want)
		}
	}
}

// Deleting an admin ends the session it has open: its token is still good,
// and is refused all the same.
func TestADeletedAdminsSessionEnds(t *testing.T) {
	f := &fakeAppAdmins{}
	app, h := appAdminsApp(f)
	ada := bearer(h, 7)
	if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", ada); resp.StatusCode != 200 {
		t.Fatalf("an active admin answered %d", resp.StatusCode)
	}
	if resp, body := adminRequest(t, app, http.MethodDelete, "/admin/v1/admins/00000000007", "", bearer(h, entity.SuperAdminID)); resp.StatusCode != 204 {
		t.Fatalf("delete answered %d %s", resp.StatusCode, body)
	}
	if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", ada); resp.StatusCode != 401 {
		t.Errorf("a deleted admin answered %d, want 401", resp.StatusCode)
	}
	for name, id := range map[string]int64{"nobody": 0, "an id that is no admin's": 9} {
		if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", bearer(h, id)); resp.StatusCode != 401 {
			t.Errorf("%s answered %d, want 401", name, resp.StatusCode)
		}
	}
	f.err = errors.New("db down")
	if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", ada); resp.StatusCode != 500 {
		t.Errorf("an unread table answered %d, want 500", resp.StatusCode)
	}
	if resp, _ := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", bearer(h, entity.SuperAdminID)); resp.StatusCode != 200 {
		t.Errorf("the superadmin answered %d with the table unread, want 200", resp.StatusCode)
	}
	if resp, _ := adminRequest(t, adminApp("s3cret"), http.MethodGet, "/admin/v1/hooks", "", ada); resp.StatusCode != 401 {
		t.Errorf("a server with no admins answered %d, want 401", resp.StatusCode)
	}
}

func TestOnlyTheSuperAdminChangesWhoCanSignIn(t *testing.T) {
	for _, tc := range []struct{ method, path, body, action string }{
		{http.MethodPost, "/admin/v1/admins", `{"email":"eve@example.com"}`, "admin.user.create"},
		{http.MethodDelete, "/admin/v1/admins/00000000007", "", "admin.user.delete"},
		{http.MethodPut, "/admin/v1/oidc", `{"enabled":true}`, "admin.oidc.update"},
	} {
		f := &fakeAppAdmins{}
		app, h := appAdminsApp(f)
		trail := captureAudit(t)
		resp, body := adminRequest(t, app, tc.method, tc.path, tc.body, bearer(h, 7))
		if resp.StatusCode != 403 || !strings.Contains(body, "Only the superadmin") || f.deleted || f.saved != nil {
			t.Errorf("%s: an admin answered %d %s", tc.action, resp.StatusCode, body)
		}
		trail.one(map[string]any{"action": tc.action, "outcome": "failure", "reason": "sys_superadmin_required", "actor": "sys_admin", "user_id": "00000000007"})
		if resp, body := adminRequest(t, app, tc.method, tc.path, tc.body, bearer(h, entity.SuperAdminID)); resp.StatusCode >= 300 {
			t.Errorf("%s: the superadmin answered %d %s", tc.action, resp.StatusCode, body)
		}
	}
}

func TestAppAdminRoutes(t *testing.T) {
	app, h := appAdminsApp(&fakeAppAdmins{})
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"list", "GET", "/admin/v1/admins", "", 200, `{"admins":[{"id":"00000000007","email":"ada@example.com","lastSignedInAt":null,"createdAt":"1970-01-01T00:00:00Z","deletedAt":null}]}`},
		{"create", "POST", "/admin/v1/admins", `{"email":"bob@example.com"}`, 201, `"email":"bob@example.com"`},
		{"create, taken", "POST", "/admin/v1/admins", `{"email":"taken@example.com"}`, 409, "taken"},
		{"create, refused", "POST", "/admin/v1/admins", `{}`, 422, "no email"},
		{"create, not json", "POST", "/admin/v1/admins", `{`, 400, "invalid request payload"},
		{"delete, unknown", "DELETE", "/admin/v1/admins/00000000009", "", 404, "not found"},
		{"read the provider", "GET", "/admin/v1/oidc", "", 200, `"clientId":"cid","hasClientSecret":true,"scopes":"openid email","icon":"data:image/png;base64,AA==","callbackUrls":["https://app.example/base/auth/admin/oidc/callback"]}`},
		{"save the provider", "PUT", "/admin/v1/oidc", `{"enabled":true,"name":"Entra"}`, 200, `{"enabled":true,"name":"Entra"`},
		{"save, not json", "PUT", "/admin/v1/oidc", `{`, 400, "invalid request payload"},
	} {
		if resp, body := adminRequest(t, app, tc.method, tc.path, tc.body, bearer(h, entity.SuperAdminID)); resp.StatusCode != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s: answered %d %s, want %d %s", tc.name, resp.StatusCode, body, tc.status, tc.want)
		}
	}
	app, h = appAdminsApp(&fakeAppAdmins{err: errors.New("db down")})
	for _, rq := range [][2]string{{"GET", "/admin/v1/admins"}, {"GET", "/admin/v1/oidc"}, {"PUT", "/admin/v1/oidc"}, {"GET", "/auth/admin/config"}, {"GET", "/auth/admin/oidc/login"}} {
		if resp, body := adminRequest(t, app, rq[0], rq[1], `{}`, bearer(h, entity.SuperAdminID)); resp.StatusCode != 500 || strings.Contains(body, "db down") {
			t.Errorf("%v with the database down: answered %d %s", rq, resp.StatusCode, body)
		}
	}
}

func TestAdminAuthConfigShowsTheProviderOnlyWhileItIsOn(t *testing.T) {
	for off, want := range map[bool]string{false: `{"oidc":{"name":"Okta","icon":"data:image/png;base64,AA=="}}`, true: `{"oidc":null}`} {
		app, _ := appAdminsApp(&fakeAppAdmins{off: off})
		if resp, body := adminRequest(t, app, "GET", "/auth/admin/config", "", nil); resp.StatusCode != 200 || body != want {
			t.Errorf("off %v: answered %d %s, want %s", off, resp.StatusCode, body, want)
		}
	}
}

// startAdminSignIn starts a sign-in, and is the state and the cookie it got.
func startAdminSignIn(t *testing.T, app *fiber.App) (string, *http.Cookie) {
	t.Helper()
	resp, body := adminRequest(t, app, "GET", "/auth/admin/oidc/login", "", nil)
	to, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != 302 || to.Host != "id.example" {
		t.Fatalf("login answered %d %s to %s", resp.StatusCode, body, to)
	}
	for _, c := range resp.Cookies() {
		if c.Name == _adminSignInCookie {
			if c.Path != "/base/auth/admin/" || !c.HttpOnly {
				t.Errorf("sign-in cookie %+v", c)
			}
			return to.Query().Get("state"), c
		}
	}
	t.Fatal("login set no cookie")
	return "", nil
}

func TestAdminOIDCSignIn(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		signIn     error
		to, reason string
		noCookie   bool
	}{
		{name: "an active admin", code: "good", to: "/base/admin/hooks"},
		{name: "someone else", code: "good", signIn: entity.ErrAdminNotAllowed, to: "/base/admin/login?error=adminNotAllowed", reason: "not_an_admin"},
		{name: "an unverified email", code: "good", signIn: entity.ErrAdminEmailUnverified, to: "/base/admin/login?error=oauth2EmailUnverified", reason: "email_unverified"},
		{name: "turned off meanwhile", code: "good", signIn: entity.ErrAdminOIDCOff, to: "/base/admin/login?error=adminOidcOff", reason: "oidc_off"},
		{name: "a refused code", code: "bad", to: "/base/admin/login?error=adminSignInFailed", reason: "exchange_failed"},
		{name: "another browser", code: "good", noCookie: true, to: "/base/admin/login?error=adminStateExpired", reason: "state_expired"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAppAdmins{signIn: tc.signIn, signInID: 41}
			app, _ := appAdminsApp(f)
			state, cookie := startAdminSignIn(t, app)
			trail := captureAudit(t)
			header := map[string]string{}
			if !tc.noCookie {
				header["Cookie"] = cookie.Name + "=" + cookie.Value
			}
			resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/callback?code="+tc.code+"&state="+url.QueryEscape(state), "", header)
			if resp.StatusCode != 302 || resp.Header.Get("Location") != tc.to {
				t.Fatalf("answered %d to %s, want %s", resp.StatusCode, resp.Header.Get("Location"), tc.to)
			}
			session := adminCookie(resp)
			if tc.reason != "" {
				if session != nil {
					t.Error("a refused sign-in set a session")
				}
				line := trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": tc.reason, "actor": "sys_admin", "method": "oidc"})
				if _, ok := line["user_id"]; ok {
					t.Errorf("a refused sign-in names an admin: %v", line)
				}
				return
			}
			trail.one(map[string]any{"action": "admin.login", "outcome": "success", "actor": "sys_admin", "user_id": monoflake.ID(7).String(), "method": "oidc"})
			resp, body := adminRequest(t, app, "GET", "/admin/v1/session", "", map[string]string{"Cookie": session.Name + "=" + session.Value})
			if resp.StatusCode != 200 || body != `{"id":"00000000007","role":"sys_admin"}` {
				t.Errorf("the session answered %d %s", resp.StatusCode, body)
			}
			// The provider turned off or replaced, the session it opened ends.
			f.signInID = 42
			if resp, _ := adminRequest(t, app, "GET", "/admin/v1/session", "", map[string]string{"Cookie": session.Name + "=" + session.Value}); resp.StatusCode != 401 {
				t.Errorf("under another provider the session answered %d, want 401", resp.StatusCode)
			}
		})
	}
}

// A users' sign-in state never finishes an admin's, even in the same browser.
func TestAUsersStateSignsNoAdminIn(t *testing.T) {
	app, h := appAdminsApp(&fakeAppAdmins{})
	state, err := h.tokenSvc.CreateOAuthStateToken("/", boundTo("oauth2:okta", "n"))
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/callback?code=good&state="+url.QueryEscape(state), "", map[string]string{"Cookie": _adminSignInCookie + "=n"})
	if adminCookie(resp) != nil || resp.Header.Get("Location") != "/base/admin/login?error=adminStateExpired" {
		t.Errorf("answered %d to %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestAdminOIDCLoginRefusals(t *testing.T) {
	app, _ := appAdminsApp(&fakeAppAdmins{off: true})
	if resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/login", "", nil); resp.Header.Get("Location") != "/base/admin/login?error=adminOidcOff" {
		t.Errorf("off: sent to %q", resp.Header.Get("Location"))
	}
	app, h := appAdminsApp(&fakeAppAdmins{})
	h.tokenSvc = &authPathTokens{stateErr: errors.New("no key")}
	if resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/login", "", nil); resp.StatusCode != 500 {
		t.Errorf("a state that cannot be signed: answered %d", resp.StatusCode)
	}
}

// The root token signs the sessions, so without one a sign-in could only end
// back at the login page: it is off, and none is audited as a success.
func TestAdminOIDCIsOffWithoutARootToken(t *testing.T) {
	app, h := appAdminsApp(&fakeAppAdmins{})
	state, cookie := startAdminSignIn(t, app)
	h.rootToken = ""
	if resp, body := adminRequest(t, app, "GET", "/auth/admin/config", "", nil); resp.StatusCode != 200 || body != `{"oidc":null,"closed":true}` {
		t.Errorf("config answered %d %s", resp.StatusCode, body)
	}
	if resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/login", "", nil); resp.Header.Get("Location") != "/base/admin/login?error=adminOidcOff" {
		t.Errorf("login sent to %q", resp.Header.Get("Location"))
	}
	trail := captureAudit(t)
	resp, _ := adminRequest(t, app, "GET", "/auth/admin/oidc/callback?code=good&state="+url.QueryEscape(state), "", map[string]string{"Cookie": cookie.Name + "=" + cookie.Value})
	if resp.Header.Get("Location") != "/base/admin/login?error=adminOidcOff" || adminCookie(resp) != nil {
		t.Errorf("callback sent to %q", resp.Header.Get("Location"))
	}
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "oidc_off"})
}

// Anybody could sign a session with a root token this repository has shown, for
// the superadmin and for an admin of the provider alike.
func TestASessionSignedWithAPublishedRootTokenIsNone(t *testing.T) {
	for token, want := range map[string]int{"agentrq": 401, "CHANGE-ME-ROOT-TOKEN": 401, " ": 401, "s3cret": 200} {
		app, h := appAdminsApp(&fakeAppAdmins{})
		h.rootToken = ownRootToken(token)
		signer := &handler{rootToken: token}
		for _, id := range []int64{entity.SuperAdminID, 7} {
			if resp, body := adminRequest(t, app, http.MethodGet, "/admin/v1/session", "", bearer(signer, id)); resp.StatusCode != want {
				t.Errorf("%q, admin %d: answered %d %s, want %d", token, id, resp.StatusCode, body, want)
			}
		}
	}
}

// Every admin's change names who made it: the point of the ids.
func TestAnAdminsChangeNamesThem(t *testing.T) {
	for id, want := range map[int64]map[string]any{
		entity.SuperAdminID: {"actor": "sys_superadmin", "user_id": "00000000001"},
		7:                   {"actor": "sys_admin", "user_id": "00000000007"},
	} {
		trail := captureAudit(t)
		h := &handler{rootToken: "s3cret", appConfig: &fakeAppConfig{}, appAdmins: &fakeAppAdmins{}}
		app := fiber.New()
		h.registerAdminRoutes(app)
		req := httptest.NewRequest(http.MethodPut, "/admin/v1/configurations/smtp", strings.NewReader(`{"value":{"port":2525}}`))
		req.Header.Set("Authorization", bearer(h, id)["Authorization"])
		if resp, err := app.Test(req); err != nil || resp.StatusCode != 200 {
			t.Fatalf("answered %v, %v", resp, err)
		}
		line := trail.one(want)
		if line["action"] != "admin.config.update" {
			b, _ := json.Marshal(line)
			t.Errorf("audited %s", b)
		}
	}
}
