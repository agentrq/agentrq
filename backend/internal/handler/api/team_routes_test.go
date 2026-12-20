// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// teamRouteParam is a path parameter of a route.
var teamRouteParam = regexp.MustCompile(`:[A-Za-z0-9_]+`)

// The Teams add-on's routes are added after every route of the server's,
// as an add-on's are: none of them may be one a route of the server's
// answers first. Each team route is stood in for by one that names it, on
// the server's own router, and asked for with ids in its path.
func TestNoCoreRouteTakesATeamRoute(t *testing.T) {
	scratch := fiber.New()
	teamapi.Routes(teamapi.Params{})(scratch.Group(_routeBasePath))
	var team []fiber.Route
	for _, r := range scratch.GetRoutes(true) {
		switch r.Method {
		case fiber.MethodGet, fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
			team = append(team, r)
		}
	}
	if len(team) < 50 {
		t.Fatalf("only %d team routes", len(team))
	}

	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	session, err := tokens.CreateToken(monoflake.ID(1).String(), "a@b.com", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	if _, err := New(Params{
		Crud:     &wsPathCrud{},
		TokenSvc: tokens,
		Router:   app.Group(_routeBasePath),
		Root:     app,
		PushCtrl: &mockPushController{},
		Sentry:   Sentry{DSN: "https://key@sentry.example.com/1"},
		AddOnRoutes: []func(fiber.Router){func(r fiber.Router) {
			for i, tr := range team {
				name := fmt.Sprintf("team route %d", i)
				r.Add([]string{tr.Method}, strings.TrimPrefix(tr.Path, _routeBasePath), func(c fiber.Ctx) error { return c.SendString(name) })
			}
		}},
	}); err != nil {
		t.Fatal(err)
	}

	id := monoflake.ID(4242).String()
	for i, tr := range team {
		path := teamRouteParam.ReplaceAllString(tr.Path, id)
		path = strings.Replace(path, "*", "docs/a.md", 1)
		req := httptest.NewRequest(tr.Method, path, nil)
		req.AddCookie(&http.Cookie{Name: "at", Value: session})
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		if want := fmt.Sprintf("team route %d", i); string(b) != want {
			t.Errorf("%s %s (%s) answered %d %q, not the team route", tr.Method, tr.Path, path, resp.StatusCode, b)
		}
	}
}
