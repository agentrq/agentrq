// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// An app is read from a bearer token of apps alone, and is then who asks,
// whatever cookie comes along.
func TestAnAppsTokenIsRead(t *testing.T) {
	person := monoflake.ID(5).String()
	letsIn := func(_ context.Context, token string) (auth.Identity, error) {
		if token != addon.NewAppToken(5, "good") {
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
		"an app":         {"Bearer " + addon.NewAppToken(5, "good"), true, http.StatusOK, false},
		"in lower case":  {"bearer " + addon.NewAppToken(5, "good"), true, http.StatusOK, false},
		"ended access":   {"Bearer " + addon.NewAppToken(5, "bad"), true, http.StatusUnauthorized, true},
		"a proxy's own":  {"Bearer else", true, http.StatusUnauthorized, true},
		"another scheme": {"Basic " + addon.NewAppToken(5, "good"), true, http.StatusUnauthorized, true},
		"nothing":        {"", true, http.StatusUnauthorized, true},
		"no apps let in": {"Bearer " + addon.NewAppToken(5, "good"), false, http.StatusUnauthorized, false},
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

// appTasks records which of the changes an app asks for reach the controller.
type appTasks struct {
	crud.Controller
	done []string
}

func (a *appTasks) CreateTask(context.Context, entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	a.done = append(a.done, "create")
	return nil, entity.ErrNotFound
}

func (a *appTasks) MoveTask(context.Context, entity.MoveTaskRequest) (*entity.MoveTaskResponse, error) {
	a.done = append(a.done, "move")
	return nil, entity.ErrNotFound
}

func (a *appTasks) UpdateScheduledTask(context.Context, entity.UpdateScheduledTaskRequest) (*entity.UpdateScheduledTaskResponse, error) {
	a.done = append(a.done, "schedule")
	return nil, entity.ErrNotFound
}

// What a request asks for besides its route's own is asked about too, of an
// app: a person is asked about by the route alone.
func TestAnAppIsAskedAboutWhatItsRequestHolds(t *testing.T) {
	const task = `{"createdBy":"human","assignee":"agent","title":"t","body":"b","cronSchedule":"0 9 * * *"`
	var asked []addon.AuthzRequest
	var may bool
	var down error
	ctrl := &appTasks{}
	h := &handler{crud: ctrl, authz: authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return may, down
	}}, 0)}
	var who auth.Identity
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(_localIdentity, who)
		return c.Next()
	})
	app.Post("/workspaces/:id/tasks", h.createTask())
	app.Put("/workspaces/:id/tasks/:taskID/scheduled", h.updateScheduledTask())
	app.Patch("/workspaces/:id/tasks/:taskID/workspace", h.moveTask())
	for _, tc := range []struct {
		name, method, path, body, scope string
		workspace                       int64
	}{
		{"create", http.MethodPost, "/workspaces/00000000001/tasks", `{"task":` + task + `,"allowAllCommands":true}}`, "task_allow_all:update", 1},
		{"schedule", http.MethodPut, "/workspaces/00000000001/tasks/00000000009/scheduled", `{"task":` + task + `,"allowAllCommands":true}}`, "task_allow_all:update", 1},
		{"move", http.MethodPatch, "/workspaces/00000000001/tasks/00000000009/workspace", `{"workspace":{"value":"00000000002"}}`, "task:move", 2},
	} {
		for _, as := range []struct {
			app  *addon.App
			may  bool
			down error
			code int
		}{{&addon.App{ID: 9}, false, nil, http.StatusForbidden}, {&addon.App{ID: 9}, false, errors.New("down"), http.StatusServiceUnavailable}, {&addon.App{ID: 9}, true, nil, http.StatusNotFound}, {nil, false, nil, http.StatusNotFound}} {
			who = auth.Identity{PersonID: monoflake.ID(5).String(), App: as.app}
			may, down, asked, ctrl.done = as.may, as.down, nil, nil
			code, got := send(t, app, tc.method, tc.path, tc.body)
			if code != as.code || (len(ctrl.done) == 1) != (as.code == http.StatusNotFound) {
				t.Errorf("%s as %+v: %d %s, did %v; want %d", tc.name, as, code, got, ctrl.done, as.code)
			}
			if as.app != nil && (len(asked) != 1 || asked[0].Scope != tc.scope || asked[0].ObjectID != tc.workspace) || as.app == nil && len(asked) != 0 {
				t.Errorf("%s as %+v: asked %+v", tc.name, as, asked)
			}
		}
	}
}

// A linked task is there only in a workspace the app may read, a fork it was
// let into with its parent too, which the add-on knows.
func TestAnAppSeesTheLinkedTasksItMayRead(t *testing.T) {
	asked := 0
	h := &handler{authz: authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked++
		if r.Scope != "task:read" || r.ObjectType != addon.ObjectWorkspace {
			t.Errorf("asked %+v", r)
		}
		return r.ObjectID == 1 || r.ObjectID == 3, map[bool]error{true: errors.New("down")}[r.ObjectID == 3]
	}}, 0)}
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		c.Locals(_localIdentity, auth.Identity{App: &addon.App{ID: 9}})
		got := h.linkedForApp(c.Context(), c, []entity.TaskBlocker{{TaskID: 6, WorkspaceID: 1}, {TaskID: 7, WorkspaceID: 2}, {TaskID: 8, WorkspaceID: 1}, {TaskID: 9, WorkspaceID: 3}})
		if len(got) != 2 || got[0].TaskID != 6 || got[1].TaskID != 8 || asked != 3 {
			t.Errorf("it sees %+v, after %d questions", got, asked)
		}
		return nil
	})
	send(t, app, http.MethodGet, "/", "")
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

func (*appTasks) CheckWorkspaceAccess(context.Context, int64, string) (bool, error) { return true, nil }

// "Always allow" outlives the answer, and the app: it takes what changing the
// workspace's settings takes.
func TestAnAppAlwaysAllowsOnlyAsItMayChangeTheWorkspace(t *testing.T) {
	var asked []addon.AuthzRequest
	may := false
	h := &handler{crud: &appTasks{}, mcpManager: &fakeMCPManager{}, authz: authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return may, nil
	}}, 0)}
	var who auth.Identity
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(_localIdentity, who)
		return c.Next()
	})
	app.Post("/workspaces/:id/tasks/:taskID/permission", h.sendPermissionVerdict())
	for _, tc := range []struct {
		app      *addon.App
		behavior string
		may      bool
		asked    int
		code     int
	}{
		{&addon.App{ID: 9}, "allow_always", false, 1, http.StatusForbidden},
		{&addon.App{ID: 9}, "allow_always", true, 1, http.StatusNotFound}, // no agent is there
		{&addon.App{ID: 9}, "allow", false, 0, http.StatusNotFound},
		{nil, "allow_always", false, 0, http.StatusNotFound},
	} {
		who, may, asked = auth.Identity{PersonID: monoflake.ID(5).String(), App: tc.app}, tc.may, nil
		code, got := send(t, app, http.MethodPost, "/workspaces/00000000001/tasks/00000000009/permission", `{"requestId":"r","behavior":"`+tc.behavior+`"}`)
		if code != tc.code || len(asked) != tc.asked || tc.asked == 1 && (asked[0].Scope != "workspace:update" || asked[0].ObjectID != 1) {
			t.Errorf("%+v: %d %s, asked %+v", tc, code, got, asked)
		}
	}
}

// Where no app is let in, a session beside an app's token does not answer for
// it: in a cluster the request is at the instance of the token's account.
func TestASessionDoesNotAnswerForAnApp(t *testing.T) {
	tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "app-test-secret", MCPSecret: "app-test-secret"})
	person := monoflake.ID(6).String()
	session, err := tokens.CreateToken(person, person, "a@example.com", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{tokenSvc: tokens}
	app := fiber.New()
	app.Get("/", h.authMiddleware(), func(fiber.Ctx) error { return nil })
	for header, want := range map[string]int{
		"": http.StatusOK, "Bearer else": http.StatusOK,
		"Bearer " + addon.NewAppToken(5, "made-up"): http.StatusUnauthorized,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", header)
		r.AddCookie(&http.Cookie{Name: "at", Value: session})
		res, err := app.Test(r)
		if err != nil || res.StatusCode != want {
			t.Errorf("%q: %+v, %v; want %d", header, res, err, want)
		}
	}
}
