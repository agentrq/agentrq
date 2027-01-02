// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

// The scopes an app is asked about besides its route's own.
const (
	_taskRead     = "task:read"
	_taskMove     = "task:move"
	_taskAllowAll = "task_allow_all:update"
)

// appToken is the access token of an app in the request, "" with none, or on a
// server that lets no app in.
func (h *handler) appToken(c fiber.Ctx) string {
	if h.appAuthn == nil {
		return ""
	}
	return auth.AppToken(c.Get(fiber.HeaderAuthorization))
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

// refusedToApp answers an app that would do what scope names to workspaceID
// besides what its route is asked about, unless it may, and reports whether it
// did. A person is asked about by the route alone.
func (h *handler) refusedToApp(ctx context.Context, c fiber.Ctx, scope string, workspaceID int64) (bool, error) {
	if appOf(c) == nil {
		return false, nil
	}
	if _, err := h.authz.Allow(ctx, SignedIn(c), scope, authz.Object{Type: addon.ObjectWorkspace, ID: workspaceID}); err != nil {
		return true, scopeRefused(c, scope, err)
	}
	return false, nil
}

// linkedForApp is what of linked the app may read. No answer about a workspace
// is no yes.
func (h *handler) linkedForApp(ctx context.Context, c fiber.Ctx, linked []entity.TaskBlocker) []entity.TaskBlocker {
	may := map[int64]bool{}
	return slices.DeleteFunc(linked, func(t entity.TaskBlocker) bool {
		if _, asked := may[t.WorkspaceID]; !asked {
			_, err := h.authz.Allow(ctx, SignedIn(c), _taskRead, authz.Object{Type: addon.ObjectWorkspace, ID: t.WorkspaceID})
			may[t.WorkspaceID] = err == nil
		}
		return !may[t.WorkspaceID]
	})
}
