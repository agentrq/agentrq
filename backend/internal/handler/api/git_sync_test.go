// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

type gitSyncCrud struct {
	crud.Controller
	err error
	saw any
	via string
}

func gitSyncState() *entity.GitSyncResponse {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	return &entity.GitSyncResponse{Enabled: true, Provider: "github", Repo: "acme/notes", Branch: "agentrq", LastSyncedAt: &at, LastCommit: "c1", LastURL: "https://github.com/acme/notes/commit/c1"}
}

func (g *gitSyncCrud) GetGitSync(_ context.Context, rq entity.GitSyncRequest) (*entity.GitSyncResponse, error) {
	g.saw, g.via = rq, "get"
	return withRepositories(gitSyncState(), rq.Repositories), g.err
}

// withRepositories adds the list a read asked for.
func withRepositories(rs *entity.GitSyncResponse, asked bool) *entity.GitSyncResponse {
	if asked {
		rs.Repositories = []entity.GitRepository{{Provider: "github", Repo: "acme/notes"}, {Provider: "gitlab", Repo: "g/sub/p"}}
	}
	return rs
}

func (g *gitSyncCrud) SaveGitSync(_ context.Context, rq entity.SaveGitSyncRequest) (*entity.GitSyncResponse, error) {
	g.saw, g.via = rq, "save"
	return gitSyncState(), g.err
}

func (g *gitSyncCrud) DeleteGitSync(_ context.Context, rq entity.GitSyncRequest) error {
	g.saw, g.via = rq, "delete"
	return g.err
}

func gitSyncApp(c crud.Controller) *fiber.App {
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		ctx.Locals("user_id", "user-1")
		return ctx.Next()
	})
	h := &handler{crud: c, router: app}
	if tg, ok := c.(teamgit.Controller); ok {
		h.teamGit = tg
	}
	h.registerGitSyncRoutes(app.Group("/workspaces"))
	return app
}

func doGitSync(t *testing.T, c crud.Controller, method, path, body string) (int, string) {
	t.Helper()
	var r *strings.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, path, nil)
	if r != nil {
		req, _ = http.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := gitSyncApp(c).Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return res.StatusCode, b.String()
}

func TestGitSyncRoutes(t *testing.T) {
	ws := monoflake.ID(4242).String()
	base := "/workspaces/" + ws + "/git-sync"
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		via                      string
		want                     any
		contains                 string
	}{
		{"the sync", http.MethodGet, base, "", 200, "get", entity.GitSyncRequest{WorkspaceID: 4242, UserID: "user-1"},
			`{"enabled":true,"provider":"github","repo":"acme/notes","branch":"agentrq","lastSyncedAt":"2026-12-02T08:00:00Z","lastCommit":"c1","lastUrl":"https://github.com/acme/notes/commit/c1"}`},
		{"the sync and its repositories", http.MethodGet, base + "?repositories=true", "", 200, "get", entity.GitSyncRequest{WorkspaceID: 4242, UserID: "user-1", Repositories: true},
			`"repositories":[{"provider":"github","repo":"acme/notes"},{"provider":"gitlab","repo":"g/sub/p"}]}`},
		{"a save", http.MethodPut, base, `{"provider":"gitlab","repo":"g/p","branch":"b"}`, 200, "save",
			entity.SaveGitSyncRequest{WorkspaceID: 4242, UserID: "user-1", Provider: "gitlab", Repo: "g/p", Branch: "b"}, `"lastCommit":"c1"`},
		{"a save of no JSON", http.MethodPut, base, `{`, 422, "", nil, "invalid request payload"},
		{"a stop", http.MethodDelete, base, "", 204, "delete", entity.GitSyncRequest{WorkspaceID: 4242, UserID: "user-1"}, ""},
		{"no workspace", http.MethodGet, "/workspaces/0/git-sync", "", 422, "", nil, "invalid request payload"},
		{"no workspace to save", http.MethodPut, "/workspaces/0/git-sync", `{}`, 422, "", nil, "invalid request payload"},
		{"no workspace to stop", http.MethodDelete, "/workspaces/0/git-sync", "", 422, "", nil, "invalid request payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &gitSyncCrud{}
			status, body := doGitSync(t, g, tc.method, tc.path, tc.body)
			if status != tc.status || !strings.Contains(body, tc.contains) {
				t.Fatalf("got %d %s", status, body)
			}
			if g.via != tc.via || !reflect.DeepEqual(g.saw, tc.want) {
				t.Fatalf("controller saw %s %#v, want %s %#v", g.via, g.saw, tc.via, tc.want)
			}
		})
	}
}

func TestGitSyncRoutes_Errors(t *testing.T) {
	base := "/workspaces/" + monoflake.ID(4242).String() + "/git-sync"
	for _, tc := range []struct {
		method, path, body string
		err                error
		status             int
		contains           string
	}{
		{http.MethodGet, base, "", errors.New("db down"), 500, ""},
		{http.MethodPut, base, `{"provider":"x"}`, &crud.SkillError{Kind: crud.SkillInvalid, Message: "choose GitHub or GitLab"}, 422, "choose GitHub or GitLab"},
		{http.MethodDelete, base, "", base_ErrNotFound(), 404, ""},
	} {
		status, body := doGitSync(t, &gitSyncCrud{err: tc.err}, tc.method, tc.path, tc.body)
		if status != tc.status || !strings.Contains(body, tc.contains) {
			t.Errorf("%s %s: got %d %s", tc.method, tc.path, status, body)
		}
	}
}

func base_ErrNotFound() error { return base.ErrNotFound }

// teamGitSyncOf is a workspace's sync as the Teams add-on gives a team
// workspace's.
func teamGitSyncOf(rs *entity.GitSyncResponse) *teamentity.TeamGitSync {
	out := &teamentity.TeamGitSync{
		Version: rs.Version, Enabled: rs.Enabled, Provider: rs.Provider, Repo: rs.Repo, Branch: rs.Branch,
		LastSyncedAt: rs.LastSyncedAt, LastCommit: rs.LastCommit, LastURL: rs.LastURL, LastError: rs.LastError,
	}
	for _, r := range rs.Repositories {
		out.Repositories = append(out.Repositories, addon.GitRepository(r))
	}
	return out
}

func (g *gitSyncCrud) GetTeamGitSync(_ context.Context, rq entity.TeamGitSyncRequest) (*teamentity.TeamGitSync, error) {
	g.saw, g.via = rq, "team get"
	if g.err != nil {
		return nil, g.err
	}
	return teamGitSyncOf(withRepositories(gitSyncState(), rq.Repositories)), nil
}

func (g *gitSyncCrud) SaveTeamGitSync(_ context.Context, rq entity.SaveTeamGitSyncRequest) (*teamentity.TeamGitSync, error) {
	g.saw, g.via = rq, "team save"
	if g.err != nil {
		return nil, g.err
	}
	rs := gitSyncState()
	rs.Version = rq.Version + 1
	return teamGitSyncOf(rs), nil
}

func (g *gitSyncCrud) DeleteTeamGitSync(_ context.Context, rq entity.TeamGitSyncRequest) (int64, error) {
	g.saw, g.via = rq, "team delete"
	return rq.Version + 1, g.err
}

func TestTeamGitSyncRoutes(t *testing.T) {
	team, tw := monoflake.ID(7).String(), monoflake.ID(8).String()
	path := "/teams/" + team + "/team-workspaces/" + tw + "/git-sync"
	user := monoflake.IDFromBase62("user-1").Int64()
	req := entity.TeamGitSyncRequest{UserID: user, TeamID: 7, TeamWorkspaceID: 8}
	saved := entity.SaveTeamGitSyncRequest{TeamGitSyncRequest: entity.TeamGitSyncRequest{UserID: user, TeamID: 7, TeamWorkspaceID: 8, Version: 3}, Provider: "github", Repo: "acme/skills", Branch: "b"}
	stopped := req
	stopped.Version = 3
	listed := req
	listed.Repositories = true
	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		via                      string
		want                     any
		contains                 string
	}{
		{"the sync", http.MethodGet, path, "", 200, "team get", req, `{"enabled":true,"provider":"github","repo":"acme/notes"`},
		{"the sync and its repositories", http.MethodGet, path + "?repositories=true", "", 200, "team get", listed, `"repositories":[{"provider":"github","repo":"acme/notes"}`},
		{"a save", http.MethodPut, path, `{"version":3,"provider":"github","repo":"acme/skills","branch":"b"}`, 200, "team save", saved, `{"version":4,"enabled":true`},
		{"a save of no JSON", http.MethodPut, path, `{`, 400, "", nil, "invalid request payload"},
		{"a save with no version", http.MethodPut, path, `{"provider":"github","repo":"a/b"}`, 400, "", nil, "invalid request payload"},
		{"a stop", http.MethodDelete, path + "?version=3", "", 200, "team delete", stopped, `{"version":4}`},
		{"a stop with no version", http.MethodDelete, path, "", 400, "", nil, "invalid request payload"},
		{"no team workspace", http.MethodGet, "/teams/" + team + "/team-workspaces/0/git-sync", "", 400, "", nil, "invalid request payload"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &gitSyncCrud{}
			status, body := doGitSync(t, g, tc.method, tc.path, tc.body)
			if status != tc.status || !strings.Contains(body, tc.contains) {
				t.Fatalf("got %d %s", status, body)
			}
			if g.via != tc.via || !reflect.DeepEqual(g.saw, tc.want) {
				t.Fatalf("controller saw %s %#v, want %s %#v", g.via, g.saw, tc.via, tc.want)
			}
		})
	}
}

func TestTeamGitSyncRoutes_Errors(t *testing.T) {
	path := "/teams/" + monoflake.ID(7).String() + "/team-workspaces/" + monoflake.ID(8).String() + "/git-sync"
	for _, tc := range []struct {
		method, path, body string
		err                error
		status             int
		contains           string
	}{
		{http.MethodGet, path, "", base_ErrNotFound(), 404, ""},
		{http.MethodPut, path, `{"version":1,"provider":"x"}`, &addon.Refusal{Status: 422, Message: "choose GitHub or GitLab"}, 422, "choose GitHub or GitLab"},
		{http.MethodPut, path, `{"version":1,"provider":"github","repo":"a/b"}`, &entity.TeamVersionError{Version: 5}, 409, `"version":5`},
		{http.MethodDelete, path + "?version=1", "", base_ErrNotFound(), 404, ""},
	} {
		status, body := doGitSync(t, &gitSyncCrud{err: tc.err}, tc.method, tc.path, tc.body)
		if status != tc.status || !strings.Contains(body, tc.contains) {
			t.Errorf("%s %s: got %d %s", tc.method, tc.path, status, body)
		}
	}
}
