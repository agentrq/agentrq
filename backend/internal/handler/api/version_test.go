// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A signed-in client reads the version and may keep it for an hour; anyone
// else is told nothing.
func TestServerVersion(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "s", MCPSecret: "s"})
	token, err := tokens.CreateToken("root", "root", rootaccount.Email, "Root", "")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	h := &handler{
		router:   app.Group("/api/v1"),
		authn:    auth.NewRootAuthenticator(tokens),
		tokenSvc: tokens,
		version:  "v0.3.5-0.27.13-1a2b3c4",
	}
	h.router.Use(h.authMiddleware())
	h.registerVersionRoutes()
	for _, tc := range []struct {
		name, cookie string
		status       int
		body, cache  string
	}{
		{"signed in", token, http.StatusOK, `{"version":"v0.3.5-0.27.13-1a2b3c4"}`, "private, max-age=3600"},
		{"signed out", "", http.StatusUnauthorized, `{"error":"unauthorized"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/version", nil)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "at", Value: tc.cookie})
			}
			res, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.status || string(body) != tc.body || res.Header.Get("Cache-Control") != tc.cache {
				t.Errorf("answered %d %s, Cache-Control %q", res.StatusCode, body, res.Header.Get("Cache-Control"))
			}
		})
	}
}
