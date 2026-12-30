// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

func TestRouteObject(t *testing.T) {
	for pattern, want := range map[string]addon.ObjectType{
		"/api/v1/workspaces":                     "",
		"/api/v1/workspaces/:id":                 addon.ObjectWorkspace,
		"/api/v1/Workspaces/:id":                 addon.ObjectWorkspace,
		"/api/v1/workspaces/:id/tasks/:taskID":   addon.ObjectWorkspace,
		"/api/v1/workspaces/*":                   addon.ObjectWorkspace,
		"/api/v1/workspaces/stats":               "",
		"/api/v1/machines/:id/sessions":          addon.ObjectMachine,
		"/api/v1/machines/codes":                 "",
		"/api/v1/sessions/:id/terminal/ticket":   kindSession,
		"/api/v1/pano/:id":                       addon.ObjectPano,
		"/api/v1/skills/:name/files/*":           addon.ObjectSkill,
		"/api/v1/skills/import":                  "",
		"/api/v1/events/:id/triggers/:triggerID": addon.ObjectEvent,
		"/api/v1/workflows/:id":                  addon.ObjectWorkflow,
		"/api/v1/hooks/:id":                      addon.ObjectHook,
		"/api/v1/hooks/registrations":            "",
		"/api/v1/hooks/registrations/:id":        addon.ObjectHookRegistration,
		"/api/v1/teams/:teamId/tasks/:taskId":    "",
		"/api/v1/teams/:teamId/workspaces/:id":   "",
		"/api/v1":                                "",
	} {
		kind, at := routeObject(pattern)
		if kind != want {
			t.Errorf("%s names %q, want %q", pattern, kind, want)
		}
		if kind != "" && !strings.ContainsAny(strings.Split(pattern, "/")[at], ":*") {
			t.Errorf("%s: segment %d holds no id", pattern, at)
		}
	}
}

type authzController struct {
	crud.Controller
	sessionWorkspace string
	missing          error
	gone             bool
}

func (c *authzController) HasObject(context.Context, addon.ObjectType, int64, string) (bool, error) {
	return !c.gone, c.missing
}

func (c *authzController) GetSkill(_ context.Context, rq entity.GetSkillRequest) (*entity.GetSkillResponse, error) {
	if c.missing != nil {
		return nil, c.missing
	}
	if strings.Contains(rq.Name, "%") {
		return nil, errors.New("asked by an encoded name")
	}
	return &entity.GetSkillResponse{Skill: entity.Skill{ID: 40}}, nil
}

func (c *authzController) GetSession(context.Context, entity.GetSessionRequest) (*entity.GetSessionResponse, error) {
	if c.missing != nil {
		return nil, c.missing
	}
	return &entity.GetSessionResponse{Session: entity.SessionView{WorkspaceID: c.sessionWorkspace, MachineID: monoflake.ID(30).String()}}, nil
}

func (c *authzController) GetEventTrigger(_ context.Context, rq entity.GetEventTriggerRequest) (*entity.GetEventTriggerResponse, error) {
	return &entity.GetEventTriggerResponse{EventTrigger: entity.EventTrigger{ID: rq.ID, EventID: 50}}, c.missing
}

func (c *authzController) ListWorkflowSteps(_ context.Context, rq entity.ListWorkflowStepsRequest) (*entity.ListWorkflowStepsResponse, error) {
	if rq.WorkflowID != 60 {
		return &entity.ListWorkflowStepsResponse{}, c.missing
	}
	return &entity.ListWorkflowStepsResponse{WorkflowSteps: []entity.WorkflowStep{{ID: 61}}}, c.missing
}

// A step and a trigger are read from where the route's pattern places them,
// with the object they are under.
func TestPathChild(t *testing.T) {
	const trigger, step = "/events/:id/triggers/:triggerID", "/workflows/:id/steps/:stepID"
	for pattern, want := range map[string]entity.PathChild{
		trigger:                         entity.PathChildTrigger,
		step:                            entity.PathChildStep,
		"/events/:id/shares/:shareId":   entity.PathChildNone,
		"/workflows/:id/steps":          entity.PathChildNone,
		"/workspaces/:id/tasks/:taskID": entity.PathChildNone,
	} {
		names := strings.Split(pattern, "/")
		last := ""
		if len(names) > 4 {
			last = monoflake.ID(51).String()
		}
		path := _routeBasePath + "/" + names[1] + "/" + monoflake.ID(50).String() + "/" + names[3] + "/" + last
		child, parent, id := pathChild(_routeBasePath+pattern, path)
		wantParent, wantID := int64(50), int64(51)
		if want == entity.PathChildNone {
			wantParent, wantID = 0, 0
		}
		if child != want || parent != wantParent || id != wantID {
			t.Errorf("%s: %d under %d, id %d; want %d, %d, %d", path, child, parent, id, want, wantParent, wantID)
		}
	}
}

// The middleware asks about what the path names, and answers a no as an object
// that is not there, or with 403 when it names none, and no answer with 503.
func TestAuthzMiddleware(t *testing.T) {
	var asked []addon.AuthzRequest
	answer, failure := true, error(nil)
	ctrl := &authzController{sessionWorkspace: monoflake.ID(10).String()}
	h := &handler{crud: ctrl, authz: authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return answer, failure
	}}, 0)}
	app := fiber.New()
	api := app.Group("/api/v1")
	api.Use(func(c fiber.Ctx) error {
		c.Locals(_localIdentity, auth.Identity{PersonID: monoflake.ID(5).String()})
		return c.Next()
	})
	api.Use(h.authzMiddleware())
	ok := func(c fiber.Ctx) error { return c.SendString("done") }
	api.Get("/workspaces/:id", ok).Name("workspace:read")
	api.Get("/skills/:name", ok).Name("skill:read")
	api.Get("/sessions/:id", ok).Name("session:read")
	api.Get("/auth/user", ok).Name("auth_user:read")
	api.Get("/unnamed", ok)
	api.Get("/workspaces", ok).Name("workspace:list")
	api.Get("/workspaces/:id/notes", ok).Name("note:list")
	h.addOnRoutes = map[string]bool{"GET /api/v1/workspaces/:id/notes": true}
	api.Delete("/events/:id/triggers/:triggerID", ok).Name("event_trigger:delete")

	call := func(path string) int {
		t.Helper()
		asked = nil
		res, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1"+path, nil))
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode
	}
	objects := func() []authz.Object {
		var out []authz.Object
		for _, r := range asked {
			out = append(out, authz.Object{Type: r.ObjectType, ID: r.ObjectID})
		}
		return out
	}
	workspace, machine := authz.Object{Type: addon.ObjectWorkspace, ID: 10}, authz.Object{Type: addon.ObjectMachine, ID: 30}
	for path, want := range map[string][]authz.Object{
		"/workspaces/" + monoflake.ID(10).String():       {workspace},
		"/WorkSpaces/" + monoflake.ID(10).String() + "/": {workspace},
		"/skills/tdd":           {{Type: addon.ObjectSkill, ID: 40}},
		"/skills/pr%2Dreviewer": {{Type: addon.ObjectSkill, ID: 40}},
		"/sessions/x":           {workspace, machine},
	} {
		if code := call(path); code != http.StatusOK || !slices.Equal(objects(), want) {
			t.Errorf("%s: %d, asked about %v, want %v", path, code, objects(), want)
		}
	}
	if code := call("/workspaces"); code != http.StatusOK || !slices.Equal(objects(), []authz.Object{{}}) {
		t.Errorf("a list: %d, asked about %v, want one question about no object", code, objects())
	}
	// Another event's trigger is not found, though the event may be changed.
	res, err := app.Test(httptest.NewRequest(http.MethodDelete, "/api/v1/events/"+monoflake.ID(52).String()+"/triggers/"+monoflake.ID(51).String(), nil))
	if err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("another event's trigger: %v %v", res, err)
	}
	// A session that works in no workspace is its machine's alone.
	ctrl.sessionWorkspace = ""
	if code := call("/sessions/x"); code != http.StatusOK || !slices.Equal(objects(), []authz.Object{machine}) {
		t.Errorf("a session with no workspace: %d %v", code, objects())
	}
	for _, path := range []string{"/auth/user", "/unnamed", "/no/such/route"} {
		if code := call(path); len(asked) != 0 || code == http.StatusForbidden {
			t.Errorf("%s: %d, asked %v", path, code, asked)
		}
	}
	// One the person does not have never reaches its handler, but for an
	// add-on's route, which may name another's.
	mine := "/workspaces/" + monoflake.ID(10).String()
	ctrl.gone = true
	if a, b := call(mine), call(mine+"/notes"); a != http.StatusNotFound || b != http.StatusOK {
		t.Errorf("not there: %d, and %d on an add-on's route", a, b)
	}
	ctrl.gone, ctrl.missing = false, errors.New("the database is down")
	if code := call(mine); code != http.StatusInternalServerError {
		t.Errorf("one that cannot be looked up: %d", code)
	}
	// A skill or a session that is not there is asked about as id 0.
	ctrl.missing = entity.ErrNotFound
	gone := func(want int) {
		t.Helper()
		for path, kind := range map[string]addon.ObjectType{"/skills/gone": addon.ObjectSkill, "/sessions/x": addon.ObjectMachine} {
			if code := call(path); code != want || !slices.Equal(objects(), []authz.Object{{Type: kind}}) {
				t.Errorf("%s: %d, want %d, asked %v", path, code, want, asked)
			}
		}
	}
	gone(http.StatusNotFound)
	answer = false
	gone(http.StatusNotFound)
	ctrl.missing = nil
	if a, b := call("/skills/tdd"), call("/workspaces"); a != http.StatusNotFound || b != http.StatusForbidden {
		t.Errorf("a no: %d about an object, %d about none", a, b)
	}
	failure = errors.New("down")
	if code := call("/skills/tdd"); code != http.StatusServiceUnavailable {
		t.Errorf("no answer: %d", code)
	}
	ctrl.missing = entity.ErrNotFound
	gone(http.StatusServiceUnavailable)
}

// Only a path of an add-on's own is left to the add-on, its HEAD too.
func TestAddOnRoutesAreKnown(t *testing.T) {
	ok := func(c fiber.Ctx) error { return nil }
	app := fiber.New()
	h := &handler{router: app.Group("/api/v1")}
	h.router.Get("/pano/:id", ok).Name("pano:read")
	if err := h.addAddOnRoutes(app, []AddOnRoutes{{AddOn: "drafts", Add: func(r fiber.Router) {
		r.Get("/pano/:id", ok).Name("pano:read")
		r.Get("/pano/:id/drafts", ok).Name("draft:list")
		r.Post("/pano/:id/drafts", ok).Name("draft:create")
	}}}); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"GET /api/v1/pano/:id/drafts": true, "HEAD /api/v1/pano/:id/drafts": true, "POST /api/v1/pano/:id/drafts": true}
	if !maps.Equal(h.addOnRoutes, want) {
		t.Errorf("the add-ons' own routes: %v, want %v", h.addOnRoutes, want)
	}
}

// An add-on's route the check could not be asked about is refused, by name.
func TestAddOnRoutesMustBeAskable(t *testing.T) {
	ok := func(c fiber.Ctx) error { return nil }
	for name, tc := range map[string]struct {
		add  func(fiber.Router)
		want string
	}{
		"named":                   {func(r fiber.Router) { r.Get("/a", ok).Name("a:read") }, ""},
		"named group and use":     {func(r fiber.Router) { r.Use(ok); r.Group("/a").Get("/b", ok).Name("a:read") }, ""},
		"unnamed":                 {func(r fiber.Router) { r.Post("/a", ok) }, "the route POST /api/v1/a has no name"},
		"unnamed, core's path":    {func(r fiber.Router) { r.Get("/core", ok); r.Get("/x", ok).Name("x:read") }, "the route GET /api/v1/core has no name"},
		"unnamed, on every verb":  {func(r fiber.Router) { r.All("/a", ok) }, "has no name"},
		"under the public path":   {func(r fiber.Router) { r.Get("/public/links", ok).Name("a:read") }, "the route GET /api/v1/public/links is under /public"},
		"the public path itself":  {func(r fiber.Router) { r.Post("/Public", ok).Name("a:read") }, "is under /public"},
		"starts like the public":  {func(r fiber.Router) { r.Get("/publications", ok).Name("a:read") }, ""},
		"used on the public path": {func(r fiber.Router) { r.Use("/public/links", ok) }, "is under /public"},
		"used on a group of it":   {func(r fiber.Router) { r.Group("/Public").Use(ok) }, "is under /public"},
		"used on every path":      {func(r fiber.Router) { r.Use(ok) }, ""},
		"part of a segment":       {func(r fiber.Router) { r.Get("/pano/:id.md", ok).Name("a:read") }, "with part of a segment"},
		"a server's route again":  {func(r fiber.Router) { r.Get("/later", ok).Name("a:read") }, `the route GET /api/v1/later is taken, and naming it "a:read" would rename it`},
		"a path the server has":   {func(r fiber.Router) { r.Get("/core", ok).Name("a:read") }, ""},
		"a mounted app": {func(r fiber.Router) {
			sub := fiber.New()
			sub.Get("/x", ok)
			r.Use("/notes", sub)
		}, "an app is mounted at /api/v1/notes"},
	} {
		app := fiber.New()
		h := &handler{router: app.Group("/api/v1")}
		h.router.Get("/core", ok).Name("core:read")
		h.router.Get("/later", ok).Name("later:read")
		err := h.addAddOnRoutes(app, []AddOnRoutes{{AddOn: "drafts", Add: tc.add}})
		if (tc.want == "") != (err == nil) || err != nil && (!strings.Contains(err.Error(), "add-on drafts: ") || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	// A router that is no app's lists no routes, and takes them as they are.
	h := &handler{router: fiber.New()}
	if err := h.addAddOnRoutes(nil, []AddOnRoutes{{AddOn: "drafts", Add: func(r fiber.Router) { r.Get("/a", ok) }}}); err != nil {
		t.Error(err)
	}
}

type identified struct {
	auth.Authenticator
	org int64
	err error
}

func (i *identified) Identify(_ context.Context, who auth.Identity) (auth.Identity, error) {
	who.OrganizationID = i.org
	return who, i.err
}

// An open stream is asked about with the organization the person is in by
// then, not the one they had when it opened.
func TestStreamRecheck(t *testing.T) {
	var asked []addon.AuthzRequest
	answer := true
	authn := &identified{org: 9}
	h := &handler{authn: authn}
	app := fiber.New()
	var recheck func(context.Context) error
	app.Get("/x", func(c fiber.Ctx) error {
		recheck = h.streamRecheck(c, auth.Identity{PersonID: monoflake.ID(5).String(), Account: monoflake.ID(9).String(), OrganizationID: 1}, 10)
		return nil
	}).Name("workspace_stream:read")
	open := func() {
		t.Helper()
		if _, err := app.Test(httptest.NewRequest(http.MethodGet, "/x", nil)); err != nil {
			t.Fatal(err)
		}
	}
	open()
	if recheck != nil {
		t.Fatal("asked again without an add-on")
	}
	h.authz = authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked = append(asked, r)
		return answer, nil
	}}, 0)
	open()
	want := addon.AuthzRequest{UserID: 5, AccountID: 9, OrganizationID: 9, Scope: "workspace_stream:read", ObjectType: addon.ObjectWorkspace, ObjectID: 10}
	if err := recheck(t.Context()); err != nil || len(asked) != 1 || asked[0] != want {
		t.Errorf("asked %+v %v", asked, err)
	}
	answer = false
	trail := captureAudit(t)
	if err := recheck(t.Context()); !errors.Is(err, authz.ErrForbidden) {
		t.Errorf("a no: %v", err)
	}
	trail.one(map[string]any{"user_id": monoflake.ID(5).String()})
	authn.err = auth.ErrUnavailable
	if err := recheck(t.Context()); !errors.Is(err, auth.ErrUnavailable) {
		t.Errorf("who they are, unanswered: %v", err)
	}
}

// A route that names no object is asked about once, about none; and the API's
// own constructor adds the check and refuses an add-on's unnamed route.
func TestNewWithAnAddOnThatDecides(t *testing.T) {
	asked := 0
	checker := authz.New(&addon.Authz{Check: func(_ context.Context, r addon.AuthzRequest) (bool, error) {
		asked++
		return r.ObjectType == "", nil
	}}, 0)
	h := &handler{authz: checker}
	app := fiber.New()
	app.Use(h.authzMiddleware())
	app.Get("/api/v1/tasks", func(c fiber.Ctx) error { return nil }).Name("task:list")
	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
	if err != nil || res.StatusCode != http.StatusOK || asked != 1 {
		t.Errorf("a list: %v %v, asked %d times", res, err, asked)
	}

	params := func(route func(fiber.Router)) Params {
		app := fiber.New()
		return Params{
			Router: app.Group(_routeBasePath), Root: app, Authz: checker,
			AddOnAuthn:  &addon.Authn{Routes: func(fiber.Router) {}},
			AddOnRoutes: []AddOnRoutes{{AddOn: "drafts", Add: route}},
		}
	}
	if _, err := New(params(func(r fiber.Router) { r.Get("/drafts", func(c fiber.Ctx) error { return nil }).Name("draft:list") })); err != nil {
		t.Errorf("a named route: %v", err)
	}
	if _, err := New(params(func(r fiber.Router) { r.Get("/drafts", func(c fiber.Ctx) error { return nil }) })); err == nil {
		t.Error("an unnamed route was taken")
	}
}
