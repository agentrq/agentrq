// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"net/http"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
)

// registerSkillRoutes serves the account's skills under /skills, and the same
// skills as one workspace sees them under /workspaces/:id/skills, where the
// switch is that workspace's own. Writing single files is left to the MCP
// tools; people import, delete and turn skills on and off.
func (h *handler) registerSkillRoutes(workspaces fiber.Router) {
	r := h.router.Group("/skills")
	r.Get("", h.searchSkills()).Name("skill:list")
	r.Post("/import", h.importSkills()).Name("skill:import")
	r.Get("/:name", h.getSkill()).Name("skill:read")
	r.Patch("/:name", h.setSkillEnabled()).Name("skill:update")
	r.Delete("/:name", h.deleteSkill()).Name("skill:delete")
	r.Get("/:name/files/*", h.getSkillFile()).Name("skill_file:read")

	workspaces.Get("/:id/skills", h.searchSkills()).Name("workspace_skill:list")
	workspaces.Get("/:id/skills/:name", h.getSkill()).Name("workspace_skill:read")
	workspaces.Patch("/:id/skills/:name", h.setSkillEnabled()).Name("workspace_skill:update")
	workspaces.Get("/:id/skills/:name/files/*", h.getSkillFile()).Name("workspace_skill_file:read")
	h.registerGitHubRoutes()
	h.registerGitLabRoutes()
}

// skillStatus is the status a skill refusal is answered with. Its message is
// written for the caller and is passed on; any other error is not.
var skillStatus = map[crud.SkillErrorKind]int{
	crud.SkillInvalid:  http.StatusUnprocessableEntity,
	crud.SkillConflict: http.StatusConflict,
	crud.SkillUpstream: http.StatusBadGateway,
}

func sendSkillError(c fiber.Ctx, err error) error {
	body, status := skillErrorBody(err)
	c.Status(status)
	return c.Send(body)
}

// skillErrorBody is the body and status a skill error is answered with.
func skillErrorBody(err error) ([]byte, int) {
	var se *crud.SkillError
	if errors.As(err, &se) {
		return mapper.FromMessageToHTTPResponse(se.Message, skillStatus[se.Kind]), skillStatus[se.Kind]
	}
	// The Teams add-on's skill refusals, and an import's.
	var rf *addon.Refusal
	if errors.As(err, &rf) {
		return mapper.FromMessageToHTTPResponse(rf.Message, rf.Status), rf.Status
	}
	return mapper.FromErrorToHTTPResponse(err)
}

func (h *handler) searchSkills() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSearchSkillsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.SearchSkills(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromSearchSkillsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getSkill() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetSkillRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetSkill(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGetSkillResponseEntityToHTTPResponse(rs))
	}
}

// setSkillEnabled turns a skill on or off for agents: in every workspace
// under /skills, in one under /workspaces/:id/skills.
func (h *handler) setSkillEnabled() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSetSkillEnabledRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.SetSkillEnabled(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromSetSkillEnabledResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getSkillFile() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetSkillFileRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetSkillFile(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGetSkillFileResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) deleteSkill() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeleteSkillRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)

		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeleteSkill(ctx, *rq); err != nil {
			return sendSkillError(c, err)
		}
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}
