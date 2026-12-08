// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// Package projectapi is the REST API of a team's projects and issues.
package projectapi

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/commercial/internal/issue"
	"github.com/agentrq/agentrq/backend/commercial/internal/project"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/internal/handler/api"
)

type handler struct {
	router   fiber.Router
	projects project.Controller
	issues   issue.Controller
}

// Routes registers the projects and issues routes on the signed-in router.
func Routes(projects project.Controller, issues issue.Controller) func(r fiber.Router) {
	return func(r fiber.Router) {
		h := &handler{router: r, projects: projects, issues: issues}
		h.registerProjectRoutes()
		h.registerIssueRoutes()
	}
}

const (
	_headerContentType = fiber.HeaderContentType
	_mimeJSON          = fiber.MIMEApplicationJSON
)

var (
	_invalidPayload = []byte(`{"error":{"message":"invalid request payload","code":400}}`)
	errBadRequest   = fiber.ErrBadRequest
	teamPathTeam    = []string{"teamId"}
)

func newContext(c fiber.Ctx) (context.Context, context.CancelFunc) { return api.NewContext(c) }

func sessionUser(c fiber.Ctx) int64 { return api.SessionUser(c) }

// teamError answers a refused request: an issue's blocker that would close
// a loop names the loop, and anything else is answered as any team
// request's refusal.
func teamError(c fiber.Ctx, err error) error {
	// The loop first: any team request's refusal logs an error it does not
	// know as the server's own.
	var b []byte
	var status int
	if ce := (*projectentity.IssueCycleError)(nil); errors.As(err, &ce) {
		b, status = projectmapper.FromIssueCycleErrorToHTTPResponse(ce), fiber.StatusUnprocessableEntity
	} else {
		b, status = api.TeamErrorBody(err)
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}

// pathIDs reads the named base62 ids from the path; false when one is not an
// id.
func pathIDs(c fiber.Ctx, names ...string) ([]int64, bool) {
	ids := make([]int64, len(names))
	for i, name := range names {
		if ids[i] = monoflake.IDFromBase62(c.Params(name)).Int64(); ids[i] == 0 {
			return nil, false
		}
	}
	return ids, true
}

// teamRoute answers a request on the ids in its path, with fn's body or
// error. A path id that is not one answers 400.
func teamRoute(names []string, fn func(c fiber.Ctx, ids []int64) ([]byte, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, names...)
		if !ok {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		b, err := fn(c, ids)
		if err == errBadRequest {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		if err != nil {
			return teamError(c, err)
		}
		if b == nil {
			return c.SendStatus(fiber.StatusNoContent)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(b)
	}
}
