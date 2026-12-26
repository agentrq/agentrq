// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
)

// adminApp serves the admin routes ahead of a middleware that refuses
// everything, so a pass proves they need the admin session and no user login.
func adminApp(rootToken string) *fiber.App {
	app := fiber.New()
	h := &handler{rootToken: rootToken, hooks: &fakeHooks{}, basePath: "/base"}
	h.registerAdminRoutes(app)
	app.Use(func(c fiber.Ctx) error { return c.SendStatus(http.StatusForbidden) })
	return app
}

func adminRequest(t *testing.T, app *fiber.App, method, url, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func adminLogin(t *testing.T, app *fiber.App, rootToken string, header map[string]string) (*http.Response, string) {
	t.Helper()
	return adminRequest(t, app, http.MethodPost, "/auth/admin/login", `{"rootToken":"`+rootToken+`"}`, header)
}

func adminCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == _adminCookie {
			return c
		}
	}
	return nil
}

func TestAdminLogin_IssuesATokenAsACookieAndForScripts(t *testing.T) {
	app := adminApp("s3cret")
	resp, body := adminLogin(t, app, "s3cret", nil)
	cookie := adminCookie(resp)
	if resp.StatusCode != http.StatusOK || cookie == nil {
		t.Fatalf("login answered %d %s with cookie %v, want 200 and an admin cookie", resp.StatusCode, body, cookie)
	}
	if cookie.Path != "/base/admin/v1" || !cookie.HttpOnly {
		t.Errorf("cookie path %q httpOnly %v, want /base/admin/v1 and httpOnly", cookie.Path, cookie.HttpOnly)
	}
	if left := time.Until(cookie.Expires); left <= 0 || left > _adminSessionTTL {
		t.Errorf("cookie expires in %v, want within %v", left, _adminSessionTTL)
	}
	var out struct{ Token string }
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.Token != cookie.Value {
		t.Fatalf("login answered %s, want the cookie's token %q", body, cookie.Value)
	}

	for name, header := range map[string]map[string]string{
		"cookie": {"Cookie": _adminCookie + "=" + cookie.Value},
		"bearer": {"Authorization": "Bearer " + out.Token},
	} {
		resp, body := adminRequest(t, app, http.MethodGet, "/admin/v1/hooks", "", header)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: hooks answered %d %s", name, resp.StatusCode, body)
		}
	}
}

func TestAdminLogin_RefusesAWrongTokenOrABadPayload(t *testing.T) {
	for name, tc := range map[string]struct {
		rootToken, body string
		status          int
	}{
		"wrong token":          {rootToken: "s3cret", body: `{"rootToken":"guess"}`, status: http.StatusUnauthorized},
		"no root token is set": {body: `{"rootToken":""}`, status: http.StatusUnauthorized},
		"not json":             {rootToken: "s3cret", body: `{`, status: http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			resp, _ := adminRequest(t, adminApp(tc.rootToken), http.MethodPost, "/auth/admin/login", tc.body, nil)
			if resp.StatusCode != tc.status || len(resp.Cookies()) != 0 {
				t.Errorf("answered %d with %d cookies, want %d and none", resp.StatusCode, len(resp.Cookies()), tc.status)
			}
		})
	}
}

// One try per client every ten minutes, right or wrong: the root token is
// accepted nowhere else, so this is all the guessing anyone gets.
func TestAdminLogin_AllowsOneTryPerClientInTheWindow(t *testing.T) {
	app := adminApp("s3cret")
	first := map[string]string{"X-Forwarded-For": "203.0.113.7, 10.0.0.1"}
	if resp, _ := adminLogin(t, app, "guess", first); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a first wrong try answered %d, want 401", resp.StatusCode)
	}
	resp, body := adminLogin(t, app, "s3cret", first)
	if resp.StatusCode != http.StatusTooManyRequests || adminCookie(resp) != nil || body != `{"error":"too many attempts"}` {
		t.Fatalf("a second try answered %d %s, want 429 and no session", resp.StatusCode, body)
	}
	if after, _ := strconv.Atoi(resp.Header.Get("Retry-After")); after < 590 || after > 601 {
		t.Errorf("Retry-After = %q, want about ten minutes", resp.Header.Get("Retry-After"))
	}

	for name, header := range map[string]map[string]string{
		"a forwarded-for header of its own": {"X-Forwarded-For": "203.0.113.8"},
		"a real-ip header of its own":       {"X-Real-IP": "198.51.100.2"},
		"no header":                         nil,
	} {
		if resp, _ := adminLogin(t, app, "s3cret", header); resp.StatusCode != http.StatusTooManyRequests {
			t.Errorf("the same connection with %s answered %d, want 429: headers it sets itself must not buy another try", name, resp.StatusCode)
		}
	}
}

// Another website's page cannot use up the try of the person reading it. A
// request that does not say so, as from a script, is tried as ever.
func TestAdminLogin_RefusesAnotherSitesPageWithoutCountingIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		sent map[string]string
		want int
	}{
		{"another site", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.test"}, http.StatusForbidden},
		{"another subdomain", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "https://blog.example.com"}, http.StatusForbidden},
		{"another site, over plain HTTP", map[string]string{"Origin": "http://evil.test"}, http.StatusForbidden},
		{"another port, over plain HTTP", map[string]string{"Origin": "http://example.com:8080"}, http.StatusForbidden},
		{"a page with no origin of its own", map[string]string{"Origin": "null"}, http.StatusForbidden},
		{"the admin page", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "https://proxied.test"}, http.StatusOK},
		{"the admin page, over plain HTTP", map[string]string{"Origin": "http://Example.com"}, http.StatusOK},
		{"the admin page, where a proxy changes the Host", map[string]string{"Origin": "http://proxied.test", "X-Requested-With": "fetch"}, http.StatusOK},
		{"a script", nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := adminApp("s3cret")
			resp, body := adminLogin(t, app, "s3cret", tc.sent)
			if signedIn := adminCookie(resp) != nil; resp.StatusCode != tc.want || signedIn != (tc.want == http.StatusOK) {
				t.Fatalf("answered %d %s, signed in %v, want %d", resp.StatusCode, body, signedIn, tc.want)
			}
			next := http.StatusTooManyRequests
			if tc.want == http.StatusForbidden {
				next = http.StatusOK
			}
			if resp, body := adminLogin(t, app, "s3cret", nil); resp.StatusCode != next {
				t.Errorf("the person's own try after it answered %d %s, want %d", resp.StatusCode, body, next)
			}
		})
	}
}

func TestLoginAttempts_ReopensAfterTheWindowAndForgetsOldClients(t *testing.T) {
	var l loginAttempts
	start := time.Unix(1_000_000, 0)
	if ok, _ := l.allow("a", start, time.Minute); !ok {
		t.Fatal("a first try was refused")
	}
	if ok, wait := l.allow("a", start.Add(20*time.Second), time.Minute); ok || wait != 40*time.Second {
		t.Fatalf("a try inside the window: allowed %v, wait %v; want refused with 40s left", ok, wait)
	}
	if ok, _ := l.allow("b", start.Add(30*time.Second), time.Minute); !ok {
		t.Fatal("another client's first try was refused")
	}
	if ok, _ := l.allow("a", start.Add(61*time.Second), time.Minute); !ok {
		t.Fatal("a try after the window was refused")
	}
	if _, kept := l.last["b"]; !kept {
		t.Error("a client still inside its window was forgotten")
	}
	l.allow("c", start.Add(200*time.Second), time.Minute)
	if len(l.last) != 1 {
		t.Errorf("remembered %v, want only the latest client once the others' windows passed", l.last)
	}
}

func TestAdminLogout_ExpiresTheCookieAtItsPath(t *testing.T) {
	resp, _ := adminRequest(t, adminApp("s3cret"), http.MethodPost, "/auth/admin/logout", "", nil)
	cookie := adminCookie(resp)
	if resp.StatusCode != http.StatusOK || cookie == nil || cookie.Value != "" ||
		cookie.Path != "/base/admin/v1" || !cookie.Expires.Before(time.Now()) {
		t.Errorf("answered %d with %+v, want 200 and an expired admin cookie", resp.StatusCode, cookie)
	}
}

func TestAdminMiddleware_RefusesWithoutAnAdminToken(t *testing.T) {
	signer := &handler{rootToken: "s3cret"}
	valid := signer.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))
	sign := func(method jwt.SigningMethod, key any, claims jwt.RegisteredClaims) string {
		s, err := jwt.NewWithClaims(method, claims).SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	soon := jwt.NewNumericDate(time.Now().Add(time.Minute))
	admin := jwt.ClaimStrings{_adminAudience}
	for name, tc := range map[string]struct {
		rootToken string
		header    map[string]string
	}{
		"nothing":                     {rootToken: "s3cret"},
		"the raw root token":          {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer s3cret"}},
		"a token but not as a bearer": {rootToken: "s3cret", header: map[string]string{"Authorization": valid}},
		"not a jwt":                   {rootToken: "s3cret", header: map[string]string{"Cookie": _adminCookie + "=abc"}},
		"expired":                     {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer " + signer.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(-time.Minute))}},
		"no expiry":                   {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer " + sign(jwt.SigningMethodHS256, signer.adminKey(), jwt.RegisteredClaims{Audience: admin})}},
		"another audience":            {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer " + sign(jwt.SigningMethodHS256, signer.adminKey(), jwt.RegisteredClaims{Audience: jwt.ClaimStrings{"users"}, ExpiresAt: soon})}},
		"another algorithm":           {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer " + sign(jwt.SigningMethodHS512, signer.adminKey(), jwt.RegisteredClaims{Audience: admin, ExpiresAt: soon})}},
		"signed with the raw token":   {rootToken: "s3cret", header: map[string]string{"Cookie": _adminCookie + "=" + sign(jwt.SigningMethodHS256, []byte("s3cret"), jwt.RegisteredClaims{Audience: admin, ExpiresAt: soon})}},
		"signed with an old token":    {rootToken: "rotated", header: map[string]string{"Authorization": "Bearer " + valid}},
		"signed in another region":    {rootToken: "s3cret", header: map[string]string{"Authorization": "Bearer " + (&handler{rootToken: "s3cret", deployment: hosts.Deployment{Region: "us"}}).adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))}},
		"no root token is set":        {header: map[string]string{"Authorization": "Bearer " + (&handler{}).adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))}},
	} {
		t.Run(name, func(t *testing.T) {
			resp, body := adminRequest(t, adminApp(tc.rootToken), http.MethodGet, "/admin/v1/hooks", "", tc.header)
			status := resp.StatusCode
			if status != http.StatusUnauthorized || body != `{"error":"admin session required"}` {
				t.Errorf("answered %d %s, want 401 admin session required", status, body)
			}
		})
	}
}
