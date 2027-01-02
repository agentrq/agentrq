// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/access"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/dberr"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// notAsked are the scopes no add-on is asked about: reading who is signed in
// works whatever it would answer. Signing out is public, behind no check. An
// app is asked about those too.
var notAsked = map[string]bool{"auth_user:read": true}

// kindSession marks a path that names a session, which is asked about as its
// workspace and its machine.
const kindSession addon.ObjectType = "session"

// objectRoutes are the paths under /api/v1 whose next segment, when it is a
// parameter, names an object an account has at its top level.
var objectRoutes = []struct {
	prefix string
	kind   addon.ObjectType
}{
	{"workspaces", addon.ObjectWorkspace},
	{"machines", addon.ObjectMachine},
	{"sessions", kindSession},
	{"pano", addon.ObjectPano},
	{"skills", addon.ObjectSkill},
	{"events", addon.ObjectEvent},
	{"workflows", addon.ObjectWorkflow},
	{"hooks", addon.ObjectHook},
	{"hooks/registrations", addon.ObjectHookRegistration},
}

// wholeParam is a path segment that is one parameter and nothing else, so what
// the handler reads from it is the whole segment.
var wholeParam = regexp.MustCompile(`^:\w+$`)

// routeObject says what a route's path names: the kind of object and which
// segment of the path holds it; "" when it names none. "/api/v1" is the first
// three segments.
func routeObject(pattern string) (addon.ObjectType, int) {
	segments := strings.Split(pattern, "/")
	for _, o := range objectRoutes {
		at := 3 + strings.Count(o.prefix, "/") + 1
		if at < len(segments) && strings.ContainsAny(segments[at], ":*+") && strings.EqualFold(strings.Join(segments[3:at], "/"), o.prefix) {
			return o.kind, at
		}
	}
	return "", 0
}

// authzMiddleware asks the add-on that decides what a signed-in person may do
// about the route that is about to run. It comes right after authMiddleware.
func (h *handler) authzMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		// A request no route serves is answered as such; only the web app's
		// fallback, outside the API, has no name. Root is never asked about, so
		// nothing is looked up for them either.
		route := c.Endpoint()
		if route == nil || route.Name == "" || appOf(c) == nil && (notAsked[route.Name] || SignedIn(c).IsRoot()) {
			return c.Next()
		}
		ctx, cancel := newContext(c)
		defer cancel()

		// Asked about first, there or not, so that the add-on failing is
		// answered alike too.
		objects, missing := h.routeObjects(ctx, c, route.Path)
		refused, err := h.authz.Allow(ctx, SignedIn(c), route.Name, objects...)
		switch {
		case errors.Is(err, authz.ErrForbidden) && refused.Type != "":
			auditFailed(c, audit.AuthAccessDecide, "not_allowed").Str("scope", route.Name).
				Str("object_type", string(refused.Type)).Str("object_id", monoflake.ID(refused.ID).String()).Msg("request refused")
			// As one that is not there: a 403 would tell which ids exist.
			err = cmp.Or(missing, error(entity.ErrNotFound))
		case err != nil:
			return scopeRefused(c, route.Name, err)
		case missing != nil:
			err = missing
		default:
			err = access.PathThere(ctx, h.crud, h.pathThere(signedin.AccountID(c), route, c.Path(), objects))
		}
		if err != nil {
			c.Set(_headerContentType, _mimeJSON)
			return sendSkillError(c, err)
		}
		return c.Next()
	}
}

// alsoAsks holds a route to a scope besides its own name, about no object.
func (h *handler) alsoAsks(scope string) fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		if _, err := h.authz.Allow(ctx, SignedIn(c), scope); err != nil {
			return scopeRefused(c, scope, err)
		}
		return c.Next()
	}
}

// scopeRefused answers a request whose check about no object did not say yes,
// for err: a no, or no answer.
func scopeRefused(c fiber.Ctx, scope string, err error) error {
	c.Set(_headerContentType, _mimeJSON)
	switch {
	case errors.Is(err, authz.ErrForbidden):
		auditFailed(c, audit.AuthAccessDecide, "not_allowed").Str("scope", scope).Msg("request refused")
		return c.Status(http.StatusForbidden).Send(mapper.FromMessageToHTTPResponse(authz.ErrForbidden.Error(), http.StatusForbidden))
	case dberr.Away(err):
		return notChecked(c, err, "")
	}
	zlog.Error().Err(err).Str("scope", scope).Msg("the add-on that decides what a person may do did not answer")
	return c.Status(http.StatusServiceUnavailable).Send(mapper.FromMessageToHTTPResponse(authz.ErrUnavailable.Error(), http.StatusServiceUnavailable))
}

// pathThere is what the request's route names, for access.PathThere: objects
// are what routeObjects read of it.
func (h *handler) pathThere(userID string, route *fiber.Route, path string, objects []authz.Object) entity.PathThereRequest {
	r := entity.PathThereRequest{UserID: userID, AddOnRoute: h.addOnRoutes[route.Method+" "+route.Path]}
	if r.AddOnRoute {
		return r
	}
	if kind, _ := routeObject(route.Path); kind != "" {
		r.Object, r.ObjectID = objects[0].Type, objects[0].ID
		r.LookedUp = kind == addon.ObjectSkill || kind == kindSession
	}
	r.Child, r.ParentID, r.ChildID = pathChild(route.Path, path)
	return r
}

// pathChild is the step of a workflow, or the trigger of an event, the path
// names, as its route's pattern places it, with the id of the one it is under.
func pathChild(pattern, path string) (child entity.PathChild, parent, id int64) {
	switch {
	case strings.HasPrefix(pattern, _routeBasePath+"/workflows/:id/steps/:"):
		child = entity.PathChildStep
	case strings.HasPrefix(pattern, _routeBasePath+"/events/:id/triggers/:"):
		child = entity.PathChildTrigger
	default:
		return entity.PathChildNone, 0, 0
	}
	// "", "api", "v1", the collection, its object, "steps" or "triggers", the id.
	segments := strings.Split(path, "/")
	return child, monoflake.IDFromBase62(segments[4]).Int64(), monoflake.IDFromBase62(segments[6]).Int64()
}

// streamRecheck is the question about who's open event stream of a workspace,
// asked while it is open: with who they are then, and a no audited. All it
// keeps of c is copied, c being another request's by the time it is asked.
func (h *handler) streamRecheck(c fiber.Ctx, who auth.Identity, workspaceID int64) func(ctx context.Context) error {
	if h.authz == nil {
		return nil
	}
	scope := c.Endpoint().Name
	authn := auth.AuthenticatorOr(h.authn, h.tokenSvc)
	r := &http.Request{
		RemoteAddr: net.JoinHostPort(c.RequestCtx().RemoteIP().String(), "0"),
		Header:     http.Header{"User-Agent": {strings.Clone(c.Get(fiber.HeaderUserAgent))}},
	}
	who.PersonID = strings.Clone(who.PersonID)
	return func(ctx context.Context) error {
		now, err := authn.Identify(ctx, who)
		if err != nil {
			return err
		}
		refused, err := h.authz.Allow(ctx, now, scope, authz.Object{Type: addon.ObjectWorkspace, ID: workspaceID})
		if errors.Is(err, authz.ErrForbidden) {
			authz.Refused(r, audit.RequestSourceAPI, now.PersonID, now.AccountID(), scope, refused)
		}
		return err
	}
}

// routeObjects are the objects the request's path names, as its route's
// pattern places them. A skill and a session are looked up, the caller's own:
// one that is not there is asked about as id 0, and comes with the error its
// handler would answer.
func (h *handler) routeObjects(ctx context.Context, c fiber.Ctx, pattern string) ([]authz.Object, error) {
	kind, at := routeObject(pattern)
	if kind == "" {
		return nil, nil
	}
	// The path as it was sent: Endpoint fills no parameters here.
	var value string
	if segments := strings.Split(c.Path(), "/"); at < len(segments) {
		value = segments[at]
	}
	// The objects are the account's: who may see them is asked about the person.
	userID := signedin.AccountID(c)
	switch kind {
	case addon.ObjectSkill:
		// Decoded as the handlers do; one that cannot be is "", no skill's name.
		name, _ := url.PathUnescape(value)
		rs, err := h.crud.GetSkill(ctx, entity.GetSkillRequest{UserID: userID, Name: name})
		if err != nil {
			return []authz.Object{{Type: kind}}, err
		}
		return []authz.Object{{Type: kind, ID: rs.Skill.ID}}, nil
	case kindSession:
		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{UserID: userID, SessionID: value})
		if err != nil {
			return authz.SessionObjects(0, 0), err
		}
		return authz.SessionObjects(monoflake.IDFromBase62(rs.Session.WorkspaceID).Int64(), monoflake.IDFromBase62(rs.Session.MachineID).Int64()), nil
	}
	return []authz.Object{{Type: kind, ID: monoflake.IDFromBase62(value).Int64()}}, nil
}

// AddOnRoutes are the routes an add-on adds to the signed-in API.
type AddOnRoutes struct {
	AddOn string
	Add   func(fiber.Router)
}

// addAddOnRoutes adds them after the server's own. With app, the server's, it
// refuses a route no one could be asked about: one with no name for a scope,
// one whose object is only a part of a segment, or a mounted app, whose routes
// are listed only later. A route of the server's is never renamed.
func (h *handler) addAddOnRoutes(app *fiber.App, routes []AddOnRoutes) error {
	for _, r := range routes {
		if app == nil {
			r.Add(h.router)
			continue
		}
		all, served := app.GetRoutes(), app.GetRoutes(true)
		r.Add(h.router)
		// Only a mounted app has no handler of its own.
		added, _ := newRoutes(all, app.GetRoutes())
		for _, route := range added {
			if len(route.Handlers) == 0 {
				return fmt.Errorf("add-on %s: an app is mounted at %s: add its routes one by one, each named by its scope", r.AddOn, route.Path)
			}
			// Never reached there: what is under it and needs no sign-in is all
			// that is answered. Here, as these hold what Use added too.
			if underPublic(route.Path) {
				return fmt.Errorf("add-on %s: the route %s %s is under %s, which is for Parts.PublicRoutes: use another path", r.AddOn, route.Method, route.Path, _publicPath)
			}
		}
		was := map[string]bool{}
		for _, route := range served {
			was[route.Method+" "+route.Path] = true
		}
		added, renamed := newRoutes(served, app.GetRoutes(true))
		for _, route := range renamed {
			return fmt.Errorf("add-on %s: the route %s %s is taken, and naming it %q would rename it: use another path", r.AddOn, route.Method, route.Path, route.Name)
		}
		for _, route := range added {
			if route.Name == "" {
				return fmt.Errorf("add-on %s: the route %s %s has no name: name it by its scope, as in .Name(\"project:read\")", r.AddOn, route.Method, route.Path)
			}
			if _, at := routeObject(route.Path); at > 0 && !wholeParam.MatchString(strings.Split(route.Path, "/")[at]) {
				return fmt.Errorf("add-on %s: the route %s %s names its object with part of a segment: make the segment one parameter, such as :id", r.AddOn, route.Method, route.Path)
			}
			// One the server has already is still served by the server.
			if was[route.Method+" "+route.Path] {
				continue
			}
			if h.addOnRoutes == nil {
				h.addOnRoutes = map[string]bool{}
			}
			h.addOnRoutes[route.Method+" "+route.Path] = true
			if route.Method == http.MethodGet { // Fiber answers its HEAD too
				h.addOnRoutes[http.MethodHead+" "+route.Path] = true
			}
		}
	}
	return nil
}

// checkNoAccountRoutes tells of a route left open to somebody with no account
// of their own that no add-on has: a page would call it and be refused. It is
// no reason not to start: it may be of an add-on that is off.
func (h *handler) checkNoAccountRoutes(app *fiber.App) {
	if app == nil || h.addOnAuthn == nil || h.addOnAuthn.NoAccount == nil {
		return
	}
	named := map[string]bool{}
	for _, route := range app.GetRoutes(true) {
		if h.addOnRoutes[route.Method+" "+route.Path] {
			named[route.Name] = true
		}
	}
	for _, name := range h.addOnAuthn.NoAccount.Open {
		if !named[name] {
			zlog.Warn().Str("route", name).Msg("NoAccount leaves a route open that no running add-on has")
		}
	}
}

// newRoutes are the routes of after that before lacks, and those of before
// that after names otherwise. A method's routes are listed as they were added,
// and Fiber makes one of a method's last path added again, so a new name there
// is that route's.
func newRoutes(before, after []fiber.Route) (added, renamed []fiber.Route) {
	names := map[string][]string{}
	for _, route := range before {
		key := route.Method + " " + route.Path
		names[key] = append(names[key], route.Name)
	}
	for _, route := range after {
		key := route.Method + " " + route.Path
		was := names[key]
		if len(was) == 0 {
			added = append(added, route)
			continue
		}
		names[key] = was[1:]
		if route.Name != was[0] {
			renamed = append(renamed, route)
		}
	}
	return added, renamed
}
