// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
)

// registerProjectRoutes adds a team's projects, their milestones, links and
// workspaces (docs/agents/projects.md). A change sends the version of what
// it changes, in its body or as ?version= on a DELETE; a refusal answers as
// a team's does.
func (h *handler) registerProjectRoutes() {
	r := h.router.Group("/teams/:teamId/projects")
	r.Get("", h.searchProjects())
	r.Post("", h.createProject())
	r.Get("/:projectId", h.getProject())
	r.Patch("/:projectId", h.updateProject())
	r.Delete("/:projectId", h.deleteProject())
	r.Post("/:projectId/milestones", h.createMilestone())
	r.Patch("/:projectId/milestones/:milestoneId", h.updateMilestone())
	r.Delete("/:projectId/milestones/:milestoneId", h.deleteMilestone())
	r.Post("/:projectId/links", h.addProjectLink())
	r.Delete("/:projectId/links/:linkId", h.removeProjectLink())
	r.Post("/:projectId/workspaces", h.addProjectWorkspace())
	r.Delete("/:projectId/workspaces/:workspaceId", h.removeProjectWorkspace())
}

var (
	projectPath          = []string{"teamId", "projectId"}
	projectMilestonePath = []string{"teamId", "projectId", "milestoneId"}
	projectLinkPath      = []string{"teamId", "projectId", "linkId"}
	projectWorkspacePath = []string{"teamId", "projectId", "workspaceId"}
)

// projectRef is the project, or one of its parts, the path names, as the
// signed-in member; ?version= as a DELETE sends it.
func projectRef(c fiber.Ctx, ids []int64) entity.ProjectRef {
	ref := entity.ProjectRef{UserID: sessionUser(c), TeamID: ids[0], ProjectID: ids[1]}
	if len(ids) > 2 {
		ref.ID = ids[2]
	}
	ref.Version, _ = strconv.ParseInt(c.Query("version"), 10, 64)
	return ref
}

// created answers 201 with b, or the refusal.
func created(c fiber.Ctx, b []byte, err error) error {
	if err != nil {
		return teamError(c, err)
	}
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(fiber.StatusCreated).Send(b)
}

func (h *handler) searchProjects() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		rq := mapper.FromHTTPRequestToSearchProjectsRequestEntity(func(k string) string { return c.Query(k) }, sessionUser(c), ids[0])
		if rq == nil {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		page, err := h.projects.SearchProjects(ctx, *rq)
		return mapper.FromProjectPageEntityToHTTPResponse(page), err
	})
}

func (h *handler) getProject() fiber.Handler {
	return teamRoute(projectPath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.projects.GetProject(ctx, projectRef(c, ids))
		return mapper.FromProjectDetailEntityToHTTPResponse(d), err
	})
}

// projectFields reads a project's request body.
func projectFields(c fiber.Ctx) (view.ProjectRequest, *entity.ProjectFields, bool) {
	var rq view.ProjectRequest
	if !mapper.FromHTTPRequestToProjectRequestView(c.Body(), &rq) {
		return rq, nil, false
	}
	f := mapper.FromProjectRequestViewToProjectFieldsEntity(rq)
	return rq, f, f != nil
}

func (h *handler) createProject() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		rq, f, valid := projectFields(c)
		if !ok || !valid {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		d, err := h.projects.CreateProject(ctx, entity.CreateProjectRequest{
			UserID: sessionUser(c), TeamID: ids[0], Fields: *f, IssueKey: rq.IssueKey, TeamVersion: rq.TeamVersion,
		})
		return created(c, mapper.FromProjectDetailEntityToHTTPResponse(d), err)
	}
}

func (h *handler) updateProject() fiber.Handler {
	return teamRoute(projectPath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		rq, f, ok := projectFields(c)
		if !ok {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		p, err := h.projects.UpdateProject(ctx, entity.UpdateProjectRequest{
			UserID: sessionUser(c), TeamID: ids[0], ProjectID: ids[1], Version: rq.Version, Fields: *f,
		})
		return mapper.FromProjectEntityToHTTPResponse(p), err
	})
}

func (h *handler) deleteProject() fiber.Handler {
	return teamRoute(projectPath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.projects.DeleteProject(ctx, projectRef(c, ids))
	})
}

// milestoneFields reads a milestone's request body.
func milestoneFields(c fiber.Ctx) (view.MilestoneRequest, bool) {
	var rq view.MilestoneRequest
	return rq, mapper.FromHTTPRequestToProjectRequestView(c.Body(), &rq)
}

func (h *handler) createMilestone() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, projectPath...)
		rq, valid := milestoneFields(c)
		if !ok || !valid {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		m, err := h.projects.CreateMilestone(ctx, projectRef(c, ids), mapper.FromMilestoneRequestViewToMilestoneFieldsEntity(rq))
		return created(c, mapper.FromProjectMilestoneEntityToHTTPResponse(m), err)
	}
}

func (h *handler) updateMilestone() fiber.Handler {
	return teamRoute(projectMilestonePath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		rq, ok := milestoneFields(c)
		if !ok {
			return nil, errBadRequest
		}
		ref := projectRef(c, ids)
		ref.Version = rq.Version
		ctx, cancel := newContext(c)
		defer cancel()
		m, err := h.projects.UpdateMilestone(ctx, ref, mapper.FromMilestoneRequestViewToMilestoneFieldsEntity(rq))
		return mapper.FromProjectMilestoneEntityToHTTPResponse(m), err
	})
}

func (h *handler) deleteMilestone() fiber.Handler {
	return teamRoute(projectMilestonePath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.projects.DeleteMilestone(ctx, projectRef(c, ids))
	})
}

func (h *handler) addProjectLink() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, projectPath...)
		var v view.ProjectLinkRequest
		if !ok || !mapper.FromHTTPRequestToProjectRequestView(c.Body(), &v) {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		rq := mapper.FromProjectLinkRequestViewToAddProjectLinkRequestEntity(v, projectRef(c, ids))
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		l, err := h.projects.AddLink(ctx, *rq)
		return created(c, mapper.FromProjectLinkEntityToHTTPResponse(l), err)
	}
}

func (h *handler) removeProjectLink() fiber.Handler {
	return teamRoute(projectLinkPath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.projects.RemoveLink(ctx, projectRef(c, ids))
	})
}

func (h *handler) addProjectWorkspace() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, projectPath...)
		var v view.ProjectWorkspaceRequest
		if !ok || !mapper.FromHTTPRequestToProjectRequestView(c.Body(), &v) {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ref := projectRef(c, ids)
		if ref.ID = monoflake.IDFromBase62(v.WorkspaceID).Int64(); ref.ID == 0 {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		w, err := h.projects.AddWorkspace(ctx, ref)
		return created(c, mapper.FromProjectWorkspaceEntityToHTTPResponse(w), err)
	}
}

func (h *handler) removeProjectWorkspace() fiber.Handler {
	return teamRoute(projectWorkspacePath, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.projects.RemoveWorkspace(ctx, projectRef(c, ids))
	})
}
