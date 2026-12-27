// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// auditTrail captures zlog for the test and reads back its audit lines.
type auditTrail struct {
	t   *testing.T
	buf *bytes.Buffer
}

func captureAudit(t *testing.T) *auditTrail {
	t.Helper()
	old := log.Logger
	audit.ResetRefusalLimits()
	t.Cleanup(func() { log.Logger = old })
	buf := &bytes.Buffer{}
	log.Logger = zerolog.New(buf)
	return &auditTrail{t: t, buf: buf}
}

// lines are the audit lines written so far, decoded.
func (a *auditTrail) lines() []map[string]any {
	a.t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(a.buf.Bytes()))
	for sc.Scan() {
		var line map[string]any
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil {
			a.t.Fatalf("not JSON: %q", sc.Text())
		}
		if line["audit"] == float64(1) {
			out = append(out, line)
		}
	}
	return out
}

// one is the only audit line written so far, which must hold want.
func (a *auditTrail) one(want map[string]any) map[string]any {
	a.t.Helper()
	lines := a.lines()
	if len(lines) != 1 {
		a.t.Fatalf("%d audit lines, want 1:\n%s", len(lines), a.buf.String())
	}
	for k, v := range want {
		if lines[0][k] != v {
			a.t.Errorf("%s = %v, want %v:\n%s", k, lines[0][k], v, a.buf.String())
		}
	}
	return lines[0]
}

// never fails if any of words reached the log, audit line or not.
func (a *auditTrail) never(words ...string) {
	a.t.Helper()
	for _, w := range words {
		if strings.Contains(a.buf.String(), w) {
			a.t.Errorf("%q reached the log:\n%s", w, a.buf.String())
		}
	}
}

func TestRootLoginIsAudited(t *testing.T) {
	cases := []struct {
		name, secret, body, reason string
		enabled                    bool
		crudErr                    error
		tokens                     *authPathTokens
	}{
		{"disabled", "s3cret", `{"rootToken":"s3cret"}`, "disabled", false, nil, &authPathTokens{}},
		{"a body that is not JSON", "s3cret", `{`, "invalid_payload", true, nil, &authPathTokens{}},
		{"the wrong token", "s3cret", `{"rootToken":"guess"}`, "invalid_token", true, nil, &authPathTokens{}},
		{"the user cannot be synced", "s3cret", `{"rootToken":"s3cret"}`, "user_sync_failed", true, errors.New("db down"), &authPathTokens{}},
		{"the session cannot be signed", "s3cret", `{"rootToken":"s3cret"}`, "token_sign_failed", true, nil, &authPathTokens{tokenErr: errors.New("no key")}},
		{"signed in", "s3cret", `{"rootToken":"s3cret"}`, "", true, nil, &authPathTokens{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			trail := captureAudit(t)
			app := authPathApp(&handler{rootLoginEnabled: tc.enabled, rootToken: tc.secret, crud: &authPathCrud{err: tc.crudErr}, tokenSvc: tc.tokens})
			errPathDo(t, app, http.MethodPost, "/auth/root/login", tc.body)

			want := map[string]any{"action": "auth.login", "method": "root", "level": "warn", "outcome": "failure", "reason": tc.reason, "ip": "0.0.0.0", "actor": "user", "request_source": "api"}
			if tc.reason == "" {
				want = map[string]any{"action": "auth.login", "method": "root", "level": "info", "outcome": "success", "user_id": "00000000007", "actor": "user", "request_source": "api"}
			}
			trail.one(want)
			trail.never("s3cret", "guess")
		})
	}
}

func TestRootLoginPastItsLimitIsAudited(t *testing.T) {
	app := authPathApp(&handler{rootLoginEnabled: true, rootToken: "s3cret", crud: &authPathCrud{}, tokenSvc: &authPathTokens{}})
	errPathDo(t, app, http.MethodPost, "/auth/root/login", `{"rootToken":"guess"}`)

	trail := captureAudit(t)
	errPathDo(t, app, http.MethodPost, "/auth/root/login", `{"rootToken":"s3cret"}`)
	trail.one(map[string]any{"action": "auth.login", "method": "root", "level": "warn", "outcome": "failure", "reason": "rate_limited", "ip": "0.0.0.0", "actor": "user", "request_source": "api"})
	trail.never("s3cret", "guess")
}

func TestAdminLoginFromAnotherSiteIsAudited(t *testing.T) {
	trail := captureAudit(t)
	adminLogin(t, adminApp("s3cret"), "s3cret", map[string]string{"Sec-Fetch-Site": "cross-site"})
	trail.one(map[string]any{"action": "admin.login", "level": "warn", "outcome": "failure", "reason": "cross_site", "ip": "0.0.0.0", "actor": "sys_superadmin"})
	trail.never("s3cret")
}

func TestLogoutIsAudited(t *testing.T) {
	trail := captureAudit(t)
	app := fiber.New()
	h := &handler{crud: &authPathCrud{}}
	app.Post("/auth/logout", func(c fiber.Ctx) error {
		signedin.Set(c, "00000000007", "00000000007")
		return c.Next()
	}, h.logout())
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (test)")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}
	trail.one(map[string]any{"action": "auth.logout", "outcome": "success", "user_id": "00000000007", "ip": "0.0.0.0",
		"user_agent": "Mozilla/5.0 (test)", "actor": "user", "request_source": "api"})
}

func TestAdminSignInIsAudited(t *testing.T) {
	trail := captureAudit(t)
	// Every try counts towards the throttle, so each starts on a fresh app.
	fresh := func() *fiber.App { return adminApp("root-secret") }

	adminRequest(t, fresh(), http.MethodPost, "/auth/admin/login", `{`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "invalid_payload", "actor": "sys_superadmin"})

	trail.buf.Reset()
	adminRequest(t, fresh(), http.MethodPost, "/auth/admin/login", `{"rootToken":"guess"}`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "invalid_token", "actor": "sys_superadmin"})

	trail.buf.Reset()
	app := fresh()
	_, body := adminRequest(t, app, http.MethodPost, "/auth/admin/login", `{"rootToken":"root-secret"}`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "success", "actor": "sys_superadmin", "user_id": "00000000001", "method": "root"})
	var signedIn struct{ Token string }
	if err := json.Unmarshal([]byte(body), &signedIn); err != nil || signedIn.Token == "" {
		t.Fatalf("sign-in answered %s", body)
	}

	trail.buf.Reset()
	if resp, _ := adminRequest(t, app, http.MethodPost, "/auth/admin/login", `{"rootToken":"root-secret"}`, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "rate_limited", "actor": "sys_superadmin"})

	// The sign-out route is public: one with no admin session writes nothing,
	// so nobody can fill the trail with admin sign-outs.
	trail.buf.Reset()
	adminRequest(t, app, http.MethodPost, "/auth/admin/logout", "", nil)
	if trail.buf.Len() != 0 {
		t.Errorf("a sign-out with no session was audited: %s", trail.buf.String())
	}
	adminRequest(t, app, http.MethodPost, "/auth/admin/logout", "", map[string]string{"Authorization": "Bearer " + signedIn.Token})
	trail.one(map[string]any{"action": "admin.logout", "outcome": "success", "actor": "sys_superadmin", "user_id": "00000000001", "request_source": "api"})
	trail.never("root-secret", "guess")
}

// A configuration change names what changed, before and after, as the
// controller gives it; the page is never sent it.
func TestAdminConfigChangesAreAudited(t *testing.T) {
	for name, tc := range map[string]struct {
		changes json.RawMessage
		want    any
	}{
		"with changes": {json.RawMessage(`[{"field":"port","before":587,"after":2525}]`), []any{map[string]any{"field": "port", "before": float64(587), "after": float64(2525)}}},
		"without":      {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			trail := captureAudit(t)
			app, auth := adminConfigApp(&fakeAppConfig{changes: tc.changes})
			_, body := hookRequest(t, app, http.MethodPut, "/admin/v1/configurations/smtp", []byte(`{"value":{"port":2525}}`), auth)
			line := trail.one(map[string]any{"action": "admin.config.update", "actor": "sys_superadmin", "request_source": "api", "key": "smtp"})
			if got, _ := json.Marshal(line["changes"]); string(got) != func() string { b, _ := json.Marshal(tc.want); return string(b) }() {
				t.Errorf("changes = %s, want %v", got, tc.want)
			}
			if strings.Contains(body, "before") {
				t.Errorf("the page was sent the changes: %s", body)
			}
		})
	}
}
