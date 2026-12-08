// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectapi

import (
	"strconv"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectentity"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectmapper"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectview"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// registerIssueRoutes adds a team's issues (docs/agents/projects.md). A
// read names the issue by its id or its identifier (ENG-42); a change names
// it by its id and sends the version it read, in its body or as ?version=
// on a DELETE. A refusal answers as a team's does.
func (h *handler) registerIssueRoutes() {
	r := h.router.Group("/teams/:teamId/issues")
	r.Get("", h.searchIssues())
	r.Post("", h.createIssue())
	r.Get("/:issueId", h.getIssue())
	r.Patch("/:issueId", h.updateIssue())
	r.Delete("/:issueId", h.deleteIssue())
	r.Post("/:issueId/work", h.workOnIssue())
	r.Delete("/:issueId/tasks/:taskId", h.unlinkIssueTask())
	r.Get("/:issueId/history", h.issueHistory())
	r.Post("/:issueId/links", h.addIssueLink())
	r.Delete("/:issueId/links/:linkId", h.removeIssueLink())
	r.Post("/:issueId/blockers", h.addIssueBlocker())
	r.Delete("/:issueId/blockers/:blockerId", h.removeIssueBlocker())
}

// issueRoute answers a request on the issue its path names, with fn's body
// or error: by its id, or by its identifier too when byIdentifier. A path
// that names none answers 400.
func issueRoute(byIdentifier bool, fn func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error)) fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ref := projectmapper.FromPathToIssueRefEntity(c.Params("issueId"), sessionUser(c), ids[0], byIdentifier)
		if ref == nil {
			return nil, errBadRequest
		}
		ref.Version, _ = strconv.ParseInt(c.Query("version"), 10, 64)
		return fn(c, *ref)
	})
}

// issueFields reads an issue's request body.
func issueFields(c fiber.Ctx) (projectview.IssueRequest, *projectentity.IssueFields, bool) {
	var rq projectview.IssueRequest
	if !projectmapper.FromHTTPRequestToProjectRequestView(c.Body(), &rq) {
		return rq, nil, false
	}
	f := projectmapper.FromIssueRequestViewToIssueFieldsEntity(rq)
	return rq, f, f != nil
}

func (h *handler) searchIssues() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		rq := projectmapper.FromHTTPRequestToSearchIssuesRequestEntity(func(k string) string { return c.Query(k) }, sessionUser(c), ids[0])
		if rq == nil {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		page, err := h.issues.SearchIssues(ctx, *rq)
		return projectmapper.FromIssuePageEntityToHTTPResponse(page), err
	})
}

func (h *handler) createIssue() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		_, f, valid := issueFields(c)
		if !ok || !valid {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.issues.CreateIssue(ctx, projectentity.CreateIssueRequest{UserID: sessionUser(c), TeamID: ids[0], Fields: *f})
		return created(c, projectmapper.FromIssueDetailEntityToHTTPResponse(d), err)
	}
}

func (h *handler) getIssue() fiber.Handler {
	return issueRoute(true, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.issues.GetIssue(ctx, ref)
		return projectmapper.FromIssueDetailEntityToHTTPResponse(d), err
	})
}

func (h *handler) updateIssue() fiber.Handler {
	return issueRoute(false, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		rq, f, ok := issueFields(c)
		if !ok {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		i, err := h.issues.UpdateIssue(ctx, projectentity.UpdateIssueRequest{
			UserID: ref.UserID, TeamID: ref.TeamID, IssueID: ref.IssueID, Version: rq.Version, Fields: *f,
		})
		return projectmapper.FromIssueEntityToHTTPResponse(i), err
	})
}

func (h *handler) deleteIssue() fiber.Handler {
	return issueRoute(false, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.issues.DeleteIssue(ctx, ref)
	})
}

func (h *handler) workOnIssue() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		var v projectview.WorkOnIssueRequest
		if !ok || !projectmapper.FromHTTPRequestToProjectRequestView(c.Body(), &v) {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ref := projectmapper.FromPathToIssueRefEntity(c.Params("issueId"), sessionUser(c), ids[0], true)
		if ref == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq := projectmapper.FromWorkOnIssueRequestViewToWorkOnIssueRequestEntity(v, *ref)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		r, err := h.issues.WorkOnIssue(ctx, *rq)
		return created(c, projectmapper.FromWorkOnIssueResponseEntityToHTTPResponse(r, ids[0]), err)
	}
}

func (h *handler) unlinkIssueTask() fiber.Handler {
	return issueRoute(false, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		if ref.ID = monoflake.IDFromBase62(c.Params("taskId")).Int64(); ref.ID == 0 {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.issues.UnlinkTask(ctx, ref)
	})
}

func (h *handler) issueHistory() fiber.Handler {
	return issueRoute(true, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		if l := c.Query("limit"); l != "" {
			n, err := strconv.Atoi(l)
			if err != nil || n < 1 {
				return nil, errBadRequest
			}
			ref.Limit = n
		}
		if cur := c.Query("cursor"); cur != "" {
			if ref.Cursor = monoflake.IDFromBase62(cur).Int64(); ref.Cursor == 0 {
				return nil, errBadRequest
			}
		}
		ctx, cancel := newContext(c)
		defer cancel()
		p, err := h.issues.ListHistory(ctx, ref)
		return projectmapper.FromIssueActivityPageEntityToHTTPResponse(p), err
	})
}

func (h *handler) addIssueLink() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		var v projectview.IssueLinkRequest
		if !ok || !projectmapper.FromHTTPRequestToProjectRequestView(c.Body(), &v) {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ref := projectmapper.FromPathToIssueRefEntity(c.Params("issueId"), sessionUser(c), ids[0], false)
		if ref == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq := projectmapper.FromIssueLinkRequestViewToAddIssueLinkRequestEntity(v, *ref)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		l, err := h.issues.AddLink(ctx, *rq)
		return created(c, projectmapper.FromIssueLinkEntityToHTTPResponse(l), err)
	}
}

func (h *handler) removeIssueLink() fiber.Handler {
	return issueRoute(false, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		if ref.ID = monoflake.IDFromBase62(c.Params("linkId")).Int64(); ref.ID <= 0 {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.issues.RemoveLink(ctx, ref)
	})
}

func (h *handler) addIssueBlocker() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		var v projectview.IssueBlockerRequest
		if !ok || !projectmapper.FromHTTPRequestToProjectRequestView(c.Body(), &v) {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ref := projectmapper.FromPathToIssueRefEntity(c.Params("issueId"), sessionUser(c), ids[0], false)
		if ref == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq := projectmapper.FromIssueBlockerRequestViewToIssueBlockerRequestEntity(v, *ref)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.issues.AddBlocker(ctx, *rq)
		return created(c, projectmapper.FromIssueDetailEntityToHTTPResponse(d), err)
	}
}

func (h *handler) removeIssueBlocker() fiber.Handler {
	return issueRoute(false, func(c fiber.Ctx, ref projectentity.IssueRef) ([]byte, error) {
		rq := projectmapper.FromIssueBlockerRequestViewToIssueBlockerRequestEntity(projectview.IssueBlockerRequest{BlockerID: c.Params("blockerId")}, ref)
		if rq == nil {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.issues.RemoveBlocker(ctx, *rq)
		return projectmapper.FromIssueDetailEntityToHTTPResponse(d), err
	})
}
