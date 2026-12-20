// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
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

func TestOAuth2CallbackIsAudited(t *testing.T) {
	exchanged := func(context.Context, string) (*auth.User, error) {
		return &auth.User{Sub: "s1", Email: "a@b.com", Name: "Ada Lovelace"}, nil
	}
	unverified := func(context.Context, string) (*auth.User, error) {
		return nil, fmt.Errorf("wrapped: %w", auth.ErrEmailNotVerified)
	}
	refused := func(context.Context, string) (*auth.User, error) { return nil, errors.New("bad code") }
	state := "&state=" + url.QueryEscape(startedHere("oauth2:gitlab")+":/workspaces")

	cases := []struct {
		name, state, reason string
		exchange            func(context.Context, string) (*auth.User, error)
		crudErr             error
		tokens              *authPathTokens
	}{
		{"signed in", state, "", exchanged, nil, &authPathTokens{}},
		{"a state made for another provider", "&state=" + url.QueryEscape(startedHere("github")+":/"), "state_expired", exchanged, nil, &authPathTokens{}},
		{"an unverified email", state, "email_unverified", unverified, nil, &authPathTokens{}},
		{"a code the provider refuses", state, "exchange_failed", refused, nil, &authPathTokens{}},
		{"no account in this region", state, "no_account_in_region", exchanged, entity.ErrNoAccountInRegion, &authPathTokens{}},
		{"no room in the license", state, "license_user_limit", exchanged, entity.ErrLicenseUserLimit, &authPathTokens{}},
		{"a user that cannot be synced", state, "user_sync_failed", exchanged, errors.New("db down"), &authPathTokens{}},
		{"a session that cannot be signed", state, "token_sign_failed", exchanged, nil, &authPathTokens{tokenErr: errors.New("no key")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			trail := captureAudit(t)
			app, _ := oauth2App("", tc.exchange, tc.crudErr, tc.tokens)
			errPathDo(t, app, http.MethodGet, "/auth/oauth2/gitlab/callback?code=c1"+tc.state, "")

			want := map[string]any{"action": "auth.login", "method": "oauth2", "provider": "gitlab", "outcome": "failure", "reason": tc.reason}
			if tc.reason == "" {
				want = map[string]any{"action": "auth.login", "method": "oauth2", "provider": "gitlab", "outcome": "success", "user_id": "00000000007"}
			}
			trail.one(want)
			trail.never("a@b.com", "Ada Lovelace")
		})
	}
}

// The provider callbacks no longer log who signed in by email and name: the
// audit line names them by id.
func TestProviderCallbacksAuditByIDAlone(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	provider := &mockAuthService{exchangeFunc: func(context.Context, string) (*auth.User, error) {
		return &auth.User{ID: "123", Email: "test@example.com", Name: "Test Person"}, nil
	}}
	crudCtrl := &mockCrudController{findOrCreateUserFunc: func(context.Context, entity.FindOrCreateUserRequest) (*entity.FindOrCreateUserResponse, error) {
		return &entity.FindOrCreateUserResponse{User: entity.User{ID: 1}}, nil
	}}
	app := fiber.New()
	h := &handler{auth: provider, githubAuth: provider, tokenSvc: tokens, crud: crudCtrl, baseURL: "http://localhost:3000"}
	app.Get("/google/callback", h.googleCallback())
	app.Get("/github/callback", h.githubCallback())

	for _, method := range []string{"google", "github"} {
		t.Run(method+" signed in", func(t *testing.T) {
			trail := captureAudit(t)
			state, _ := tokens.CreateOAuthStateToken("/", startedHere(method))
			if _, err := app.Test(withSignInCookie(httptest.NewRequest(http.MethodGet, "/"+method+"/callback?code=c&state="+state, nil))); err != nil {
				t.Fatal(err)
			}
			trail.one(map[string]any{"action": "auth.login", "method": method, "outcome": "success", "user_id": "00000000001"})
			trail.never("test@example.com", "Test Person")
		})
		t.Run(method+" refused", func(t *testing.T) {
			trail := captureAudit(t)
			if _, err := app.Test(withSignInCookie(httptest.NewRequest(http.MethodGet, "/"+method+"/callback?code=c&state=forged", nil))); err != nil {
				t.Fatal(err)
			}
			trail.one(map[string]any{"action": "auth.login", "method": method, "outcome": "failure", "reason": "state_expired"})
		})
	}
}

func TestLogoutIsAudited(t *testing.T) {
	trail := captureAudit(t)
	app := fiber.New()
	h := &handler{crud: &authPathCrud{}}
	app.Post("/auth/logout", func(c fiber.Ctx) error {
		c.Locals("user_id", "00000000007")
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
	fresh := func() *fiber.App { return adminApp("root-secret", &fakeMCPManager{}) }

	adminRequest(t, fresh(), http.MethodPost, "/auth/admin/login", `{`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "invalid_payload", "actor": "admin"})

	trail.buf.Reset()
	adminRequest(t, fresh(), http.MethodPost, "/auth/admin/login", `{"rootToken":"guess"}`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "invalid_token", "actor": "admin"})

	trail.buf.Reset()
	app := fresh()
	_, body := adminRequest(t, app, http.MethodPost, "/auth/admin/login", `{"rootToken":"root-secret"}`, nil)
	trail.one(map[string]any{"action": "admin.login", "outcome": "success", "actor": "admin"})
	var signedIn struct{ Token string }
	if err := json.Unmarshal([]byte(body), &signedIn); err != nil || signedIn.Token == "" {
		t.Fatalf("sign-in answered %s", body)
	}

	trail.buf.Reset()
	if resp, _ := adminRequest(t, app, http.MethodPost, "/auth/admin/login", `{"rootToken":"root-secret"}`, nil); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
	trail.one(map[string]any{"action": "admin.login", "outcome": "failure", "reason": "rate_limited", "actor": "admin"})

	// The sign-out route is public: one with no admin session writes nothing,
	// so nobody can fill the trail with admin sign-outs.
	trail.buf.Reset()
	adminRequest(t, app, http.MethodPost, "/auth/admin/logout", "", nil)
	if trail.buf.Len() != 0 {
		t.Errorf("a sign-out with no session was audited: %s", trail.buf.String())
	}
	adminRequest(t, app, http.MethodPost, "/auth/admin/logout", "", map[string]string{"Authorization": "Bearer " + signedIn.Token})
	trail.one(map[string]any{"action": "admin.logout", "outcome": "success", "actor": "admin", "request_source": "api"})
	trail.never("root-secret", "guess")
}

// A team route audits what it did only when it did it, naming the path's ids.
func TestAuditedTeamRoute(t *testing.T) {
	var err error
	app := fiber.New()
	app.Delete("/teams/:teamId/members/:userId", func(c fiber.Ctx) error {
		c.Locals("user_id", "0000000000A")
		return c.Next()
	}, auditedTeamRoute(audit.TeamMemberRemove, teamPathMember, auditMember, func(fiber.Ctx, []int64) ([]byte, error) {
		return nil, err
	}))

	trail := captureAudit(t)
	errPathDo(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004", "")
	trail.one(map[string]any{"action": "team.member_remove", "outcome": "success", "user_id": "0000000000A", "team_id": "00000000003", "target_user_id": "00000000004"})

	// A refused change is audited as refused: a non-member probing a team
	// is answered 404 like a missing one, and the trail keeps it.
	trail.buf.Reset()
	err = entity.ErrNotFound
	errPathDo(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004", "")
	trail.one(map[string]any{"action": "team.member_remove", "outcome": "failure", "reason": "not_found", "user_id": "0000000000A", "team_id": "00000000003"})

	// A server error is no refusal.
	trail.buf.Reset()
	err = errors.New("database is down")
	errPathDo(t, app, http.MethodDelete, "/teams/00000000003/members/00000000004", "")
	if lines := trail.lines(); len(lines) != 0 {
		t.Errorf("a server error was audited as a refusal: %v", lines)
	}
}

// Every path an audited team route reads names each of its ids.
func TestTeamAuditFieldsMatchTheirPaths(t *testing.T) {
	for _, pair := range [][2][]string{
		{teamPathTeam, auditTeam}, {teamPathMember, auditMember}, {teamPathInvitation, auditInvitation},
		{teamPathShare, auditWorkspace}, {teamPathShare, auditPanoDoc},
	} {
		if len(pair[0]) != len(pair[1]) {
			t.Errorf("path %v has %d ids, audited as %v", pair[0], len(pair[0]), pair[1])
		}
	}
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
			line := trail.one(map[string]any{"action": "admin.config_update", "actor": "admin", "request_source": "api", "key": "smtp"})
			if got, _ := json.Marshal(line["changes"]); string(got) != func() string { b, _ := json.Marshal(tc.want); return string(b) }() {
				t.Errorf("changes = %s, want %v", got, tc.want)
			}
			if strings.Contains(body, "before") {
				t.Errorf("the page was sent the changes: %s", body)
			}
		})
	}
}
