// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/backend/storedlink"
)

// The `at` cookie is only a header the client sends, so the middleware must
// refuse every token that is not a signed-in person's session. An agent's
// workspace MCP token used to pass here, and opened the owner's whole account.
func TestAuthMiddleware_AcceptsOnlyASession(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	h := &handler{tokenSvc: tokens}
	app := fiber.New()
	app.Use(h.authMiddleware())
	app.Get("/auth/user", h.getAuthenticatedUser())

	get := func(t *testing.T, cookie string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/auth/user", nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "at", Value: cookie})
		}
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}

	t.Run("a session is let in", func(t *testing.T) {
		session, _ := tokens.CreateToken("user-1", "user-1", "a@b.com", "A", "")
		if got := get(t, session); got != http.StatusOK {
			t.Errorf("status = %d, want 200", got)
		}
	})

	t.Run("a picture saved at a bucket that is private now is shown from the server", func(t *testing.T) {
		storedlink.SetMoves(storedlink.Move{From: "https://s3/b", To: "https://app/storage"})
		defer storedlink.SetMoves()
		session, _ := tokens.CreateToken("user-1", "user-1", "a@b.com", "A", "https://s3/b/avatars/u-1/a.png")
		req := httptest.NewRequest(http.MethodGet, "/auth/user", nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: session})
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			Picture string `json:"picture"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.Picture != "https://app/storage/avatars/u-1/a.png" {
			t.Errorf("picture = %q, %v", body.Picture, err)
		}
	})

	t.Run("no cookie is refused", func(t *testing.T) {
		if got := get(t, ""); got != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", got)
		}
	})

	others := map[string]func() (string, error){
		"workspace MCP token":  func() (string, error) { return tokens.CreateMCPToken("user-1", "", "ws1", "access") },
		"supervisor MCP token": func() (string, error) { return tokens.CreateMCPToken("user-1", "", "coremcp", "access") },
		"refresh token":        func() (string, error) { return tokens.CreateRefreshToken("user-1") },
		"terminal ticket":      func() (string, error) { return tokens.CreateTerminalTicket("user-1", "user-1", "42") },
		"browser ticket":       func() (string, error) { return tokens.CreateBrowserTicket("user-1", "user-1") },
	}
	for name, mint := range others {
		t.Run("a "+name+" is refused", func(t *testing.T) {
			token, err := mint()
			if err != nil {
				t.Fatalf("mint: %v", err)
			}
			if got := get(t, token); got != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", got)
			}
		})
	}
}

// The user carries the add-ons that are on, and every add-on the server
// has, on or off; an empty list when there is none.
func TestAuthenticatedUserNamesTheAddOnsOn(t *testing.T) {
	for _, tc := range []struct {
		addOns, linked []string
		want           string
	}{
		{nil, nil, `"addons":[]`},
		{nil, nil, `"linkedAddons":[]`},
		{[]string{"webhook"}, []string{"teams", "webhook"}, `"addons":["webhook"]`},
		{[]string{"webhook"}, []string{"teams", "webhook"}, `"linkedAddons":["teams","webhook"]`},
	} {
		h := &handler{addOns: tc.addOns, linkedAddOns: tc.linked}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			signedin.Set(c, "u1", "u1")
			return h.getAuthenticatedUser()(c)
		})
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/auth/user", nil))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), tc.want) {
			t.Errorf("%v: %d %s", tc.addOns, res.StatusCode, body)
		}
	}
}

// A session of another region is told where it belongs.
func TestAuthMiddleware_AnotherRegionsSessionIsToldItsURL(t *testing.T) {
	tokens := func(r auth.Region) auth.TokenService {
		return auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret", Region: r})
	}
	h := &handler{tokenSvc: tokens(auth.Region{ID: "us", Others: map[string]auth.RegionURLs{"eu": {App: "https://eu.app.example.com"}}})}
	app := fiber.New()
	app.Use(h.authMiddleware())
	session, _ := tokens(auth.Region{ID: "eu"}).CreateToken("user-1", "user-1", "a@b.com", "A", "")
	req := httptest.NewRequest(http.MethodGet, "/auth/user", nil)
	req.AddCookie(&http.Cookie{Name: "at", Value: session})
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusUnauthorized || string(body) != `{"error":"this token is from another region (eu): use https://eu.app.example.com"}` {
		t.Errorf("= %d %s", res.StatusCode, body)
	}
}
