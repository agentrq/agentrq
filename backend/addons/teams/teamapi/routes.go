// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/team"
	"github.com/agentrq/agentrq/backend/addons/teams/teamgit"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/addons/teams/teamview"
	"github.com/agentrq/agentrq/backend/audit"
)

// Params is what the team routes run on: the team controllers, and the
// functions of addon.Host of the same names.
type Params struct {
	Teams  team.Controller
	View   teamview.Controller
	Skills teamskill.Controller
	Git    teamgit.Controller

	UserID       func(c fiber.Ctx) string
	Request      func(c fiber.Ctx) (context.Context, context.CancelFunc)
	Audit        func(c fiber.Ctx, a audit.Action) *zerolog.Event
	AuditRefused func(c fiber.Ctx, a audit.Action, reason string) *zerolog.Event
	SendFile     func(c fiber.Ctx, f addon.File) error
}

const (
	_headerContentType = fiber.HeaderContentType
	_mimeJSON          = fiber.MIMEApplicationJSON
	_mimeEventStream   = "text/event-stream"
)

// _invalidPayload is the body of a request refused before any controller
// reads it.
var _invalidPayload = []byte(`{"error":{"message":"invalid request payload","code":400}}`)

// handler serves the team routes over p.
type handler struct{ p Params }

// Routes adds the team routes to the signed-in /api/v1 router: teams, their
// members, invitations and activity, the sharing of workspaces and Pano
// docs, team mode, team workspaces' skills and git sync.
func Routes(p Params) func(r fiber.Router) {
	h := &handler{p: p}
	return func(r fiber.Router) {
		h.registerTeamSkillRoutes(r)
		h.registerTeamGitSyncRoutes(r)
		h.registerTeamRoutes(r)
		h.registerTeamViewRoutes(r)
	}
}

// userID is the signed-in caller's id.
func (h *handler) userID(c fiber.Ctx) int64 {
	return monoflake.IDFromBase62(h.p.UserID(c)).Int64()
}
