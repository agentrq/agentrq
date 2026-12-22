// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
)

// routes are Teams' routes, as it adds them to the server's REST API.
func routes(t *testing.T) []fiber.Route {
	t.Helper()
	app := fiber.New()
	teamapi.Routes(teamapi.Params{})(app)
	out := slices.DeleteFunc(app.GetRoutes(true), func(r fiber.Route) bool {
		return !slices.Contains([]string{fiber.MethodGet, fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete}, r.Method)
	})
	if len(out) < 50 {
		t.Fatalf("only %d routes", len(out))
	}
	return out
}

// Teams' routes come after every route of the server's: none of them may be
// one a route of the server's answers first. Each is stood in for by one that
// names it, and asked for with ids in its path.
func TestServer_NoRouteOfTheServersTakesATeamRoute(t *testing.T) {
	all := routes(t)
	s := serve(t, serving{parts: func(p *addon.Parts) {
		p.Routes = func(r fiber.Router) {
			for i, tr := range all {
				r.Add([]string{tr.Method}, tr.Path, func(c fiber.Ctx) error { return c.SendString(fmt.Sprintf("team route %d", i)) })
			}
		}
	}})
	param := regexp.MustCompile(`:[A-Za-z0-9_]+`)
	for i, tr := range all {
		path := strings.Replace(param.ReplaceAllString(tr.Path, b62(4242)), "*", "docs/a.md", 1)
		if status, body := s.Call(alice, tr.Method, path, ""); body != fmt.Sprintf("team route %d", i) {
			t.Errorf("%s %s (%s) answered %d %q, not the team route", tr.Method, tr.Path, path, status, body)
		}
	}
}

// openapi.yaml describes every route of Teams, and none it does not have.
func TestOpenAPIDescribesTheRoutes(t *testing.T) {
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	described := []string{}
	for path, item := range doc.Paths {
		for method := range item {
			if method != "parameters" {
				described = append(described, strings.ToUpper(method)+" "+path)
			}
		}
	}
	param, served := regexp.MustCompile(`:([A-Za-z0-9_]+)`), []string{}
	for _, r := range routes(t) {
		served = append(served, r.Method+" "+strings.Replace(param.ReplaceAllString(r.Path, "{$1}"), "*", "{path}", 1))
	}
	for _, r := range served {
		if !slices.Contains(described, r) {
			t.Errorf("openapi.yaml does not describe %s", r)
		}
	}
	for _, r := range described {
		if !slices.Contains(served, r) {
			t.Errorf("openapi.yaml describes %s, which Teams does not serve", r)
		}
	}
}

// What Teams refuses is answered as the server answers the same refusal of
// its own, byte for byte: something not there, something not valid, a host
// that is down and a failure of its own.
func TestServer_TeamsRefusesAsTheServerDoes(t *testing.T) {
	s := serve(t, serving{})
	same := func(what string, status int, own, team [3]string) {
		t.Helper()
		ownStatus, ownBody := s.Call(alice, own[0], own[1], own[2])
		teamStatus, teamBody := s.Call(alice, team[0], team[1], team[2])
		if ownStatus != status || teamStatus != status || ownBody != teamBody {
			t.Errorf("%s: the server answers %d %s, and Teams %d %s, want both %d", what, ownStatus, ownBody, teamStatus, teamBody, status)
		}
	}
	same("a skill that is not there", http.StatusNotFound, [3]string{"GET", "/skills/nope", ""}, [3]string{"GET", skillsPath(backend, "/"+b62(9)), ""})
	same("a sync to an unknown host", http.StatusUnprocessableEntity,
		[3]string{"PUT", "/workspaces/" + b62(alpha) + "/git-sync", `{"provider":"svn","repo":"a/b"}`}, [3]string{"PUT", syncPath(backend), `{"provider":"svn","repo":"a/b","version":1}`})
	same("an import of no repository", http.StatusUnprocessableEntity,
		[3]string{"POST", "/skills/import", `{"url":"not a repository"}`}, [3]string{"POST", skillsPath(backend, "/import"), `{"url":"not a repository"}`})
	s.GitHub.Down(true)
	same("an import from a host that is down", http.StatusBadGateway,
		[3]string{"POST", "/skills/import", `{"url":"` + superpowers + `"}`}, [3]string{"POST", skillsPath(backend, "/import"), `{"url":"` + superpowers + `"}`})
	streamed := func(path string) string {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1"+path, strings.NewReader(`{"url":"`+superpowers+`"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "text/event-stream")
		s.SignIn(r, alice)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Body.String()
	}
	if own, team := streamed("/skills/import"), streamed(skillsPath(backend, "/import")); own != team || !strings.Contains(team, `event: result`+"\n"+`data: {"status":502,`) {
		t.Errorf("a streamed import from a host that is down: the server answers %s, and Teams %s", own, team)
	}
	s.FailDB(func(op string, tx *gorm.DB) error {
		if op == "query" || op == "row" {
			return errors.New(errInjected)
		}
		return nil
	})
	defer s.FailDB(nil)
	same("a failure", http.StatusInternalServerError, [3]string{"GET", "/skills", ""}, [3]string{"GET", "/teams", ""})
}

// A team workspace's git sync is answered as a workspace's is, but for the
// team's version.
func TestServer_ATeamWorkspacesGitSyncReadsAsAWorkspaces(t *testing.T) {
	g := serveGit(t, serving{})
	g.save(alpha, "skill://deploy", md("deploy", "d"), 0)
	read := func(path string) map[string]json.RawMessage {
		t.Helper()
		status, body := g.Call(alice, "GET", path+"?repositories=true", "")
		var out map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &out); status != http.StatusOK || err != nil {
			t.Fatalf("%s answered %d %s", path, status, body)
		}
		return out
	}
	compare := func(when string) {
		t.Helper()
		own, team := read("/workspaces/"+b62(alpha)+"/git-sync"), read(syncPath(backend))
		delete(team, "version")
		for _, what := range []map[string]json.RawMessage{own, team} {
			for _, at := range []string{"lastSyncedAt", "lastCommit", "lastUrl"} {
				var v string
				if _, is := what[at]; is && (json.Unmarshal(what[at], &v) != nil || v == "") {
					t.Errorf("%s %s is %s", when, at, what[at])
				}
				if at == "lastSyncedAt" && v != "" {
					if _, err := time.Parse(time.RFC3339Nano, v); err != nil {
						t.Error(err)
					}
				}
				if v != "" {
					what[at] = json.RawMessage(`"there"`)
				}
			}
		}
		if a, b := quoted(own), quoted(team); a != b {
			t.Errorf("%s a workspace's reads %s, and a team workspace's %s", when, a, b)
		}
	}
	compare("before either is set")
	g.syncWorkspace()
	g.synced(alice, func() { g.syncTeam(alice, backend, 1) })
	compare("once both are")
	g.GitHub.Down(true)
	g.synced(alice, func() { g.save(alpha, "skill://second", md("second", "d"), 0) })
	compare("after a push that failed")
}
