// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// Every route behind the sign-in is refused a closed account but those named
// here: a route added tomorrow is closed without anyone saying so.
func TestEveryRouteIsClosedByDefault(t *testing.T) {
	if got, want := slices.Sorted(maps.Keys(ownRoutes)), []string{
		"account:delete", "account:export", "account_settings:read", "auth_user:read", "push_subscription:delete",
	}; !slices.Equal(got, want) {
		t.Fatalf("the person's own routes are %v, want %v", got, want)
	}

	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "closed-api-secret", MCPSecret: "closed-mcp-secret"})
	session, err := tokens.CreateToken(monoflake.ID(42).String(), "a@example.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	ok := func(c fiber.Ctx) error { return c.SendString("in") }
	app := fiber.New()
	_, err = New(Params{
		Router:   app.Group("/api/v1"),
		Root:     app,
		TokenSvc: tokens,
		PushCtrl: struct{ pushctrl.Controller }{},
		Sentry:   Sentry{DSN: "https://key@sentry.example.com/1"},
		Closed: &Closed{
			Is:      func(userID int64) bool { return userID == 42 },
			Pages:   []string{"/billing"},
			Message: "closed here",
			Open:    []string{"billing:read"},
		},
		AddOnRoutes: []AddOnRoutes{{AddOn: "billing", Add: func(r fiber.Router) {
			r.Get("/billing", ok).Name("billing:read")
			r.Get("/brand-new", ok).Name("brandnew:read")
		}}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	do := func(method, path string) (*http.Response, string) {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: session})
		res, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		body, _ := io.ReadAll(res.Body)
		return res, string(body)
	}

	param := regexp.MustCompile(`:\w+|\*`)
	refused := 0
	for _, r := range app.GetRoutes(true) {
		path, under := cutAPIPrefix(r.Path)
		if !under || publicRoutes[r.Method+" "+path] || ownRoutes[r.Name] || r.Name == "billing:read" {
			continue
		}
		res, body := do(r.Method, param.ReplaceAllString(r.Path, "1"))
		want := `{"error":{"code":403,"message":"closed here","page":"/billing","reason":"account_closed"}}`
		if r.Method == http.MethodHead {
			want = ""
		}
		if res.StatusCode != http.StatusForbidden || res.Header.Get(HeaderAccountState) != "closed" || body != want {
			t.Errorf("%s %s (%s): %d %s", r.Method, r.Path, r.Name, res.StatusCode, body)
		}
		refused++
	}
	if refused < 100 {
		t.Errorf("only %d routes were tried", refused)
	}
	if res, body := do("GET", "/api/v1/billing"); res.StatusCode != http.StatusOK || body != "in" {
		t.Errorf("a route the add-on names: %d %s", res.StatusCode, body)
	}
	if res, body := do("GET", "/api/v1/brand-new"); res.StatusCode != http.StatusForbidden || !strings.Contains(body, "account_closed") {
		t.Errorf("a new route: %d %s", res.StatusCode, body)
	}
}
