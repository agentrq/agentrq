// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// notAsked are the scopes no add-on is asked about: reading who is signed in,
// and signing out, work whatever it would answer.
var notAsked = map[string]bool{"auth_user:read": true, "auth_session:delete": true}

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
		// fallback, outside the API, has no name.
		route := c.Endpoint()
		if route == nil || route.Name == "" || notAsked[route.Name] {
			return c.Next()
		}
		ctx, cancel := newContext(c)
		defer cancel()

		objects, err := h.routeObjects(ctx, c, route.Path)
		if err != nil {
			c.Set(_headerContentType, _mimeJSON)
			return sendSkillError(c, err)
		}
		refused, err := h.authz.Allow(ctx, SignedIn(c), route.Name, objects...)
		switch {
		case errors.Is(err, authz.ErrForbidden):
			auditFailed(c, audit.AuthAccessDecide, "not_allowed").Str("scope", route.Name).
				Str("object_type", string(refused.Type)).Str("object_id", monoflake.ID(refused.ID).String()).Msg("request refused")
			c.Set(_headerContentType, _mimeJSON)
			return c.Status(http.StatusForbidden).Send(mapper.FromMessageToHTTPResponse(authz.ErrForbidden.Error(), http.StatusForbidden))
		case err != nil:
			zlog.Error().Err(err).Str("scope", route.Name).Msg("the add-on that decides what a person may do did not answer")
			c.Set(_headerContentType, _mimeJSON)
			return c.Status(http.StatusServiceUnavailable).Send(mapper.FromMessageToHTTPResponse(authz.ErrUnavailable.Error(), http.StatusServiceUnavailable))
		}
		return c.Next()
	}
}

// routeObjects are the objects the request's path names, as its route's
// pattern places them. A skill and a session are looked up, the caller's own:
// one that is not there is answered as the handler would.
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
	userID := SignedIn(c).UserID
	switch kind {
	case addon.ObjectSkill:
		rs, err := h.crud.GetSkill(ctx, entity.GetSkillRequest{UserID: userID, Name: value})
		if err != nil {
			return nil, err
		}
		return []authz.Object{{Type: kind, ID: rs.Skill.ID}}, nil
	case kindSession:
		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{UserID: userID, SessionID: value})
		if err != nil {
			return nil, err
		}
		return SessionObjects(monoflake.IDFromBase62(rs.Session.WorkspaceID).Int64(), monoflake.IDFromBase62(rs.Session.MachineID).Int64()), nil
	}
	return []authz.Object{{Type: kind, ID: monoflake.IDFromBase62(value).Int64()}}, nil
}

// SessionObjects are what a session is asked about: the workspace it works
// in, when it has one, then the machine it runs on.
func SessionObjects(workspaceID, machineID int64) []authz.Object {
	machine := authz.Object{Type: addon.ObjectMachine, ID: machineID}
	if workspaceID == 0 {
		return []authz.Object{machine}
	}
	return []authz.Object{{Type: addon.ObjectWorkspace, ID: workspaceID}, machine}
}

// AddOnRoutes are the routes an add-on adds to the signed-in API.
type AddOnRoutes struct {
	AddOn string
	Add   func(fiber.Router)
}

// addAddOnRoutes adds them after the server's own. With app, the server's, it
// refuses a route no one could be asked about: one with no name for a scope,
// or whose object is only a part of a segment.
func (h *handler) addAddOnRoutes(app *fiber.App, routes []AddOnRoutes) error {
	for _, r := range routes {
		before := map[string]int{}
		if app != nil {
			for _, route := range app.GetRoutes(true) {
				before[route.Method+" "+route.Path]++
			}
		}
		r.Add(h.router)
		if app == nil {
			continue
		}
		for _, route := range app.GetRoutes(true) {
			key := route.Method + " " + route.Path
			// A method's routes are listed as they were added, so those past
			// the count from before are this add-on's.
			if before[key] > 0 {
				before[key]--
				continue
			}
			if route.Name == "" {
				return fmt.Errorf("add-on %s: the route %s has no name: name it by its scope, as in .Name(\"project:read\")", r.AddOn, key)
			}
			if _, at := routeObject(route.Path); at > 0 && !wholeParam.MatchString(strings.Split(route.Path, "/")[at]) {
				return fmt.Errorf("add-on %s: the route %s names its object with part of a segment: make the segment one parameter, such as :id", r.AddOn, key)
			}
		}
	}
	return nil
}
