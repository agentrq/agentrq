// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// appToken is the access token of an app in the request's Authorization, "" with
// none, or on a server that lets no app in. Any other Authorization is not
// read: a proxy in front may add one for itself.
func (h *handler) appToken(c fiber.Ctx) string {
	if h.appAuthn == nil {
		return ""
	}
	scheme, token, _ := strings.Cut(c.Get(fiber.HeaderAuthorization), " ")
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, addon.AppTokenPrefix) {
		return ""
	}
	return token
}

// unauthorized answers a request nobody is signed in for. Where apps are let
// in it says where one reads how (RFC 9728 §5.1).
func (h *handler) unauthorized(c fiber.Ctx) error {
	if h.appAuthn != nil {
		c.Set(fiber.HeaderWWWAuthenticate, `Bearer resource_metadata="`+h.baseURL+"/.well-known/oauth-protected-resource"+_routeBasePath+`"`)
	}
	return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
}

// appOf is the app that asks for the person, nil for the person.
func appOf(c fiber.Ctx) *addon.App { return SignedIn(c).App }

// appID is its id for an audit line, "" for the person.
func appID(c fiber.Ctx) string {
	if app := appOf(c); app != nil {
		return monoflake.ID(app.ID).String()
	}
	return ""
}

// seenByApp is what of workspaces the app was let into, with their forks; all
// of them for the person.
func seenByApp(app *addon.App, workspaces []entity.Workspace) []entity.Workspace {
	if app == nil {
		return workspaces
	}
	return slices.DeleteFunc(workspaces, func(w entity.Workspace) bool {
		return !slices.Contains(app.WorkspaceIDs, w.ID) && (w.ForkOfID == 0 || !slices.Contains(app.WorkspaceIDs, w.ForkOfID))
	})
}

// refuseAppLink answers an app that would link a task to something its path
// does not name, and which may be outside the workspaces it was let into.
func refuseAppLink(c fiber.Ctx) error {
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(http.StatusForbidden).Send(mapper.FromMessageToHTTPResponse("an app cannot link a task to other tasks, events, workflows or docs", http.StatusForbidden))
}

// linkedForApp is what of linked is in a workspace the app was let into.
func linkedForApp(app *addon.App, linked []entity.TaskBlocker) []entity.TaskBlocker {
	return slices.DeleteFunc(linked, func(t entity.TaskBlocker) bool { return !slices.Contains(app.WorkspaceIDs, t.WorkspaceID) })
}
