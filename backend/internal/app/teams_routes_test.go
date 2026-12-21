// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"gopkg.in/yaml.v3"

	"github.com/agentrq/agentrq/backend/addons/teams"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/internal/apispec"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	pushctrl "github.com/agentrq/agentrq/backend/internal/controller/push"
	"github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// The REST API's routes with Teams: the server's own, then the Teams
// add-on's after them, as an add-on's are added.

// apiBasePath is where the REST API's routes are served.
const apiBasePath = "/api/v1"

// teamRouteParam is a path parameter of a route.
var teamRouteParam = regexp.MustCompile(`:[A-Za-z0-9_]+`)

// routeCrud and routePush stand in for the controllers the server's routes
// are made over: making them calls none.
type routeCrud struct{ crud.Controller }

type routePush struct{ pushctrl.Controller }

// teamRoutes are the Teams add-on's routes, as it adds them under the
// REST API's base path: their methods and paths.
func teamRoutes(t *testing.T) []fiber.Route {
	t.Helper()
	scratch := fiber.New()
	teamapi.Routes(teamapi.Params{})(scratch.Group(apiBasePath))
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
	return team
}

// apiWith is the server's REST API on its own router, with addOnRoutes
// added as an add-on's are, on tokens.
func apiWith(t *testing.T, tokens auth.TokenService, addOnRoutes ...func(fiber.Router)) *fiber.App {
	t.Helper()
	app := fiber.New()
	if _, err := api.New(api.Params{
		Crud:        &routeCrud{},
		TokenSvc:    tokens,
		Router:      app.Group(apiBasePath),
		Root:        app,
		PushCtrl:    &routePush{},
		Sentry:      api.Sentry{DSN: "https://key@sentry.example.com/1"},
		AddOnRoutes: addOnRoutes,
	}); err != nil {
		t.Fatal(err)
	}
	return app
}

// The Teams add-on's routes are added after every route of the server's,
// as an add-on's are: none of them may be one a route of the server's
// answers first. Each team route is stood in for by one that names it, on
// the server's own router, and asked for with ids in its path.
func TestNoCoreRouteTakesATeamRoute(t *testing.T) {
	team := teamRoutes(t)
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	session, err := tokens.CreateToken(monoflake.ID(1).String(), "a@b.com", "Ada", "")
	if err != nil {
		t.Fatal(err)
	}
	app := apiWith(t, tokens, func(r fiber.Router) {
		for i, tr := range team {
			name := fmt.Sprintf("team route %d", i)
			r.Add([]string{tr.Method}, strings.TrimPrefix(tr.Path, apiBasePath), func(c fiber.Ctx) error { return c.SendString(name) })
		}
	})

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

// specBackend is the backend folder, relative to this package: its
// openapi.yaml describes the server's routes, and the Teams add-on's
// fragment, addons/teams/openapi.yaml, merged in (internal/apispec), the
// add-on's. The REST API handler's own test checks the server's are all in
// the first.
const specBackend = "../.."

// specMuxRoutes are the paths the standard-library mux in app.go serves,
// before the REST API's router.
var specMuxRoutes = []string{
	"GET /events/stream",
	"GET /workspaces/{id}/events",
	"GET /browser/connect",
}

var specParam = regexp.MustCompile(`:([A-Za-z0-9_]+)`)

// specRoute is a route as openapi.yaml names it: its method, and its path
// under the base path with Fiber's `:name` as `{name}` and a trailing `*`
// as `{path}`.
func specRoute(method, path string) string {
	path = strings.TrimPrefix(path, apiBasePath)
	if strings.HasSuffix(path, "/*") {
		path = strings.TrimSuffix(path, "*") + "{path}"
	}
	return method + " " + specParam.ReplaceAllString(path, "{$1}")
}

// specOperations are the operations openapi.yaml with the Teams add-on's
// fragment describes, as specRoute names them.
func specOperations(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := apispec.Load(specBackend, teams.AddOn.Name)
	if err != nil {
		t.Fatalf("openapi.yaml with the Teams add-on's: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.yaml is not valid YAML: %v", err)
	}
	methods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	ops := map[string]bool{}
	for path, item := range doc.Paths {
		for key := range item {
			if methods[key] {
				ops[strings.ToUpper(key)+" "+path] = true
			}
		}
	}
	if len(ops) == 0 {
		t.Fatal("openapi.yaml declares no operations")
	}
	return ops
}

// Every route of the Teams add-on is in its fragment of openapi.yaml, as
// the server's own are in the server's.
func TestOpenAPIDocumentsEveryTeamRoute(t *testing.T) {
	ops := specOperations(t)
	var undocumented []string
	for _, r := range teamRoutes(t) {
		if route := specRoute(r.Method, r.Path); !ops[route] {
			undocumented = append(undocumented, route)
		}
	}
	sort.Strings(undocumented)
	if len(undocumented) > 0 {
		t.Errorf("team routes openapi.yaml does not describe:\n  %s\n\nAdd them to backend/addons/teams/openapi.yaml.", strings.Join(undocumented, "\n  "))
	}
}

// openapi.yaml, with the Teams add-on's fragment, describes no route that
// the server with Teams does not serve.
func TestOpenAPIDescribesNoRouteThatIsGone(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "test-secret", MCPSecret: "test-secret"})
	app := apiWith(t, tokens, teamapi.Routes(teamapi.Params{}))
	served := map[string]bool{}
	for _, r := range app.GetRoutes(true) {
		served[specRoute(r.Method, r.Path)] = true
	}
	for _, r := range specMuxRoutes {
		served[r] = true
	}
	var phantom []string
	for op := range specOperations(t) {
		if !served[op] {
			phantom = append(phantom, op)
		}
	}
	sort.Strings(phantom)
	if len(phantom) > 0 {
		t.Errorf("openapi.yaml describes routes the server does not serve:\n  %s\n\n"+
			"Remove them from backend/openapi.yaml, or the Teams add-on's from backend/addons/teams/openapi.yaml, or fix the path.", strings.Join(phantom, "\n  "))
	}
}
