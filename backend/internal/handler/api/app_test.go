// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// An app is read from a bearer token of apps alone, and is then who asks,
// whatever cookie comes along.
func TestAnAppsTokenIsRead(t *testing.T) {
	person := monoflake.ID(5).String()
	letsIn := func(_ context.Context, token string) (auth.Identity, error) {
		if token != addon.AppTokenPrefix+"good" {
			return auth.Identity{}, addon.ErrNotSignedIn
		}
		return auth.Identity{PersonID: person, App: &addon.App{ID: 9}}, nil
	}
	for name, tc := range map[string]struct {
		header string
		apps   bool
		code   int
		tells  bool
	}{
		"an app":         {"Bearer " + addon.AppTokenPrefix + "good", true, http.StatusOK, false},
		"in lower case":  {"bearer " + addon.AppTokenPrefix + "good", true, http.StatusOK, false},
		"ended access":   {"Bearer " + addon.AppTokenPrefix + "bad", true, http.StatusUnauthorized, true},
		"a proxy's own":  {"Bearer else", true, http.StatusUnauthorized, true},
		"another scheme": {"Basic " + addon.AppTokenPrefix + "good", true, http.StatusUnauthorized, true},
		"nothing":        {"", true, http.StatusUnauthorized, true},
		"no apps let in": {"Bearer " + addon.AppTokenPrefix + "good", false, http.StatusUnauthorized, false},
	} {
		h := &handler{tokenSvc: auth.NewTokenService(auth.TokenConfig{APISecret: "app-test-secret", MCPSecret: "app-test-secret"}), baseURL: "https://app.example.com"}
		if tc.apps {
			h.appAuthn = letsIn
		}
		var who auth.Identity
		var line audit.Client
		app := fiber.New()
		app.Get("/", h.authMiddleware(), func(c fiber.Ctx) error {
			who = SignedIn(c)
			line, _ = audit.ClientFromContext(c.Context())
			return nil
		})
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.header != "" {
			r.Header.Set("Authorization", tc.header)
		}
		res, err := app.Test(r)
		if err != nil || res.StatusCode != tc.code {
			t.Fatalf("%s: %+v, %v; want %d", name, res, err, tc.code)
		}
		if tells := strings.Contains(res.Header.Get("WWW-Authenticate"), `"https://app.example.com/.well-known/oauth-protected-resource/api/v1"`); tells != tc.tells {
			t.Errorf("%s: WWW-Authenticate is %q", name, res.Header.Get("WWW-Authenticate"))
		}
		if tc.code == http.StatusOK && (who.App == nil || who.App.ID != 9 || line.AppID != monoflake.ID(9).String()) {
			t.Errorf("%s: it is %+v, audited as %+v", name, who, line)
		}
	}
}

func TestWhatAnAppSees(t *testing.T) {
	app := &addon.App{WorkspaceIDs: []int64{1}}
	all := func() []entity.Workspace {
		return []entity.Workspace{{ID: 1}, {ID: 2}, {ID: 3, ForkOfID: 1}, {ID: 4, ForkOfID: 2}}
	}
	ids := func(ws []entity.Workspace) (out []int64) {
		for _, w := range ws {
			out = append(out, w.ID)
		}
		return out
	}
	if got := ids(seenByApp(app, all())); !slices.Equal(got, []int64{1, 3}) {
		t.Errorf("an app sees the workspaces %v", got)
	}
	if got := seenByApp(nil, all()); len(got) != 4 {
		t.Errorf("the person sees %v", got)
	}
	if got := linkedForApp(app, []entity.TaskBlocker{{TaskID: 8, WorkspaceID: 1}, {TaskID: 9, WorkspaceID: 2}}); len(got) != 1 || got[0].TaskID != 8 {
		t.Errorf("an app sees the linked tasks %+v", got)
	}
}

type appSlack struct{ wsPathSlack }

func (*appSlack) GetWorkspaceSlackConfig(context.Context, int64, string) (*entity.SlackConfig, error) {
	return &entity.SlackConfig{AuthURL: "https://slack.example.com/connect"}, nil
}

// The link adds the workspace to whichever Slack opens it.
func TestAnAppIsGivenNoSlackLink(t *testing.T) {
	h := &handler{slackCtrl: &appSlack{}}
	for app, want := range map[string]string{"": "https://slack.example.com/connect", "9": ""} {
		var ws entity.Workspace
		h.enrichWorkspaceSlack(audit.ContextWithClient(context.Background(), audit.Client{AppID: app}), &ws, "5")
		if ws.Slack == nil || ws.Slack.AuthURL != want {
			t.Errorf("for the app %q the link is %+v", app, ws.Slack)
		}
	}
}

func TestAnAppLinksNoTask(t *testing.T) {
	h := &handler{}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(_localIdentity, auth.Identity{App: &addon.App{ID: 9}})
		return c.Next()
	})
	app.Post("/workspaces/:id/tasks", h.createTask())
	app.Patch("/workspaces/:id/tasks/:taskID/blockers", h.updateBlockerTaskIDs())
	const task = `{"createdBy":"human","assignee":"human","title":"t"`
	for _, body := range []string{task + `,"eventId":"00000000005"}`, task + `,"workflowId":"00000000005"}`} {
		if code, got := send(t, app, http.MethodPost, "/workspaces/00000000001/tasks", `{"task":`+body+`}`); code != http.StatusForbidden {
			t.Errorf("%s: %d %s", body, code, got)
		}
	}
	for _, more := range []string{`"blockerTaskIds":["00000000005"]`, `"panoDocId":"00000000005"`} {
		if code, got := send(t, app, http.MethodPost, "/workspaces/00000000001/tasks", `{"task":`+task+`},`+more+`}`); code != http.StatusForbidden {
			t.Errorf("%s: %d %s", more, code, got)
		}
	}
	if code, _ := send(t, app, http.MethodPatch, "/workspaces/00000000001/tasks/00000000009/blockers", `{"addTaskIds":[]}`); code != http.StatusForbidden {
		t.Errorf("blockers: %d", code)
	}
}
