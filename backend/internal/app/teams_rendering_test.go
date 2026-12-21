// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	teamctrl "github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teamapi"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// tmTeamRoutes is the team routes over p, with the server's host functions,
// signed in as user.
func tmTeamRoutes(p teamapi.Params, user string) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", user)
		return c.Next()
	})
	teamapi.Routes(tmHost(p))(app.Group("/api/v1"))
	return app
}

// tmSend sends a request to app, with a JSON body when body is set, and
// accepting accept when it is set.
func tmSend(t *testing.T, app *fiber.App, method, path, body, accept string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// tmFailingTeams is a team controller whose list answers err.
type tmFailingTeams struct {
	teamctrl.Controller
	err error
}

func (c tmFailingTeams) ListTeams(context.Context, int64) ([]teamentity.Team, error) {
	return nil, c.err
}

// Every error the team controllers answer with, but a replaced version,
// which the team routes alone answer, is answered by the team routes as the
// server answers it: a refusal with its message, a team's own refusal as
// the server answers a refusal of its status, with the reason a screen
// tells it by, and anything else as the server's own errors are.
func TestTeamErrorsMatchTheServersRendering(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		// status is a team refusal's, which the server knows only as a
		// refusal of that status; reason is the one it carries.
		status int
		reason string
	}{
		{"a refusal", &addon.Refusal{Status: 422, Message: "choose GitHub or GitLab"}, 0, ""},
		{"a wrapped refusal past 500", fmt.Errorf("import: %w", &addon.Refusal{Status: 502, Message: "GitHub is down"}), 0, ""},
		{"not found", addon.ErrNotFound, 0, ""},
		{"the server's not found", entity.ErrNotFound, 0, ""},
		{"a wrapped not found", fmt.Errorf("team: %w", addon.ErrNotFound), 0, ""},
		{"an invalid value", &teamentity.TeamError{Kind: teamentity.TeamInvalid, Message: "name the team"}, http.StatusUnprocessableEntity, ""},
		{"a forbidden change", &teamentity.TeamError{Kind: teamentity.TeamForbidden, Message: "invitations are turned off on this server"}, http.StatusForbidden, ""},
		{"a conflict", &teamentity.TeamError{Kind: teamentity.TeamConflict, Message: "already invited"}, http.StatusConflict, ""},
		{"the most teams", &teamentity.TeamError{Kind: teamentity.TeamConflict, Message: "you are in 5 teams", Reason: teamentity.TeamLimitReason}, http.StatusConflict, teamentity.TeamLimitReason},
		{"a gone invitation", &teamentity.TeamError{Kind: teamentity.TeamGone, Message: "this invitation expired"}, http.StatusGone, ""},
		{"a cap", &teamentity.TeamError{Kind: teamentity.TeamThrottled, Message: "too many invitations today"}, http.StatusTooManyRequests, ""},
		{"a row's version conflict", addon.ErrVersionConflict, 0, ""},
		{"anything else", errors.New("database unavailable"), 0, ""},
	} {
		var want []byte
		var status int
		var rf *addon.Refusal
		var te *teamentity.TeamError
		switch {
		case errors.As(tc.err, &rf):
			want, status = mapper.FromMessageToHTTPResponse(rf.Message, rf.Status), rf.Status
		case errors.As(tc.err, &te):
			want, status = mapper.FromMessageToHTTPResponse(te.Message, tc.status), tc.status
			if tc.reason != "" {
				want = []byte(strings.Replace(string(want), "}}", `,"reason":"`+tc.reason+`"}}`, 1))
			}
		default:
			want, status = mapper.FromErrorToHTTPResponse(tc.err)
		}
		app := tmTeamRoutes(teamapi.Params{Teams: tmFailingTeams{err: tc.err}}, tmAlice)
		if gotStatus, got := tmSend(t, app, http.MethodGet, "/teams", "", ""); gotStatus != status || got != string(want) {
			t.Errorf("%s: %d %s, the server's %d %s", tc.name, gotStatus, got, status, want)
		}
	}
}

// A team workspace's git sync is answered byte for byte as the server
// answers a workspace's.
func TestTeamGitSyncMatchesTheServersRendering(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	for _, s := range []teamentity.TeamGitSync{
		{},
		{Repositories: []addon.GitRepository{}},
		{Version: 4, Enabled: true, Provider: "gitlab", Repo: "g/p", Branch: "b", LastSyncedAt: &at, LastCommit: "c1", LastURL: "https://x/c1", LastError: "no",
			Repositories: []addon.GitRepository{{Provider: "github", Repo: "o/r"}, {Provider: "gitlab", Repo: "g/sub/p"}}},
	} {
		core := &entity.GitSyncResponse{Version: s.Version, Enabled: s.Enabled, Provider: s.Provider, Repo: s.Repo, Branch: s.Branch,
			LastSyncedAt: s.LastSyncedAt, LastCommit: s.LastCommit, LastURL: s.LastURL, LastError: s.LastError}
		for _, r := range s.Repositories {
			core.Repositories = append(core.Repositories, entity.GitRepository(r))
		}
		if got, want := string(teamapi.FromTeamGitSyncEntityToHTTPResponse(&s)), string(mapper.FromGitSyncResponseEntityToHTTPResponse(core)); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

// tmRefusingSkills is a team skill controller whose save and import answer
// the server's own skill refusals, as the host hands them to Teams.
type tmRefusingSkills struct{ teamskill.Controller }

func (tmRefusingSkills) SaveTeamSkillFile(context.Context, teamentity.SaveTeamSkillFileRequest) (*teamentity.TeamSkillFileResponse, error) {
	return nil, crud.AddOnSkillError(&crud.SkillError{Kind: crud.SkillConflict, Message: "taken"})
}

func (tmRefusingSkills) ImportTeamSkills(context.Context, teamentity.ImportTeamSkillsRequest) (*teamentity.ImportTeamSkillsResponse, error) {
	return nil, crud.AddOnSkillError(&crud.SkillError{Kind: crud.SkillUpstream, Message: "GitHub is down"})
}

// A skill refusal of the server's reaches the team skill routes as the
// server's own skill routes would answer it, streamed or not.
func TestServerSkillRefusalsReachTheTeamSkillRoutes(t *testing.T) {
	id := func(n int64) string { return monoflake.ID(n).String() }
	tw := "/teams/" + id(1) + "/team-workspaces/" + id(50) + "/skills"
	app := tmTeamRoutes(teamapi.Params{Skills: tmRefusingSkills{}}, id(77))
	if status, body := tmSend(t, app, http.MethodPut, tw+"/"+id(9)+"/files/a.md", `{"content":"x"}`, ""); status != http.StatusConflict || !strings.Contains(body, `"taken"`) {
		t.Errorf("a save of a taken name answered %d %s", status, body)
	}
	if status, body := tmSend(t, app, http.MethodPost, tw+"/import", `{"url":"u"}`, ""); status != http.StatusBadGateway || !strings.Contains(body, "GitHub is down") {
		t.Errorf("an import GitHub failed answered %d %s", status, body)
	}
	if status, body := tmSend(t, app, http.MethodPost, tw+"/import", `{"url":"u"}`, "text/event-stream"); status != http.StatusOK || !strings.Contains(body, "event: result\ndata: {\"status\":502,\"body\":{") {
		t.Errorf("a streamed import GitHub failed answered %d %s", status, body)
	}
}
