// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	crudctl "github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
)

// registerGitSyncRoutes serve where a workspace's skills and memory are
// pushed, on GitHub or GitLab.
func (h *handler) registerGitSyncRoutes(workspaces fiber.Router) {
	workspaces.Get("/:id/git-sync", h.gitSync(crudctl.Controller.GetGitSync))
	workspaces.Put("/:id/git-sync", h.saveGitSync())
	workspaces.Delete("/:id/git-sync", h.deleteGitSync())

	t := h.router.Group("/teams/:teamId/team-workspaces/:teamWorkspaceId/git-sync")
	t.Get("", h.getTeamGitSync())
	t.Put("", h.saveTeamGitSync())
	t.Delete("", h.deleteTeamGitSync())
}

// gitSync answers a request naming only the workspace with what run, a
// controller method, makes of it. The controller is read per request.
func (h *handler) gitSync(run func(c crudctl.Controller, ctx context.Context, rq crud.GitSyncRequest) (*crud.GitSyncResponse, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := run(h.crud, ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGitSyncResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) saveGitSync() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSaveGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.SaveGitSync(ctx, *rq)
		if err != nil {
			return sendSkillError(c, err)
		}
		return c.Send(mapper.FromGitSyncResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) deleteGitSync() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGitSyncRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = c.Locals("user_id").(string)
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeleteGitSync(ctx, *rq); err != nil {
			return sendSkillError(c, err)
		}
		c.Status(http.StatusNoContent)
		return nil
	}
}

// getTeamGitSync answers a team workspace's git sync to a member of its
// team, and 404 to anyone else.
func (h *handler) getTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.teamGit.GetTeamGitSync(ctx, crud.TeamGitSyncRequest{
			UserID: sessionUser(c), TeamID: ids[0], TeamWorkspaceID: ids[1], Repositories: fiber.Query[bool](c, "repositories"),
		})
		if err != nil {
			return nil, err
		}
		return mapper.FromGitSyncResponseEntityToHTTPResponse(teamGitSync(rs)), nil
	})
}

// teamGitSync is a team workspace's git sync as a workspace's is answered.
func teamGitSync(t *teamentity.TeamGitSync) *crud.GitSyncResponse {
	out := &crud.GitSyncResponse{
		Version: t.Version, Enabled: t.Enabled, Provider: t.Provider, Repo: t.Repo, Branch: t.Branch,
		LastSyncedAt: t.LastSyncedAt, LastCommit: t.LastCommit, LastURL: t.LastURL, LastError: t.LastError,
	}
	if t.Repositories != nil {
		out.Repositories = make([]crud.GitRepository, len(t.Repositories))
		for i, r := range t.Repositories {
			out.Repositories[i] = crud.GitRepository(r)
		}
	}
	return out
}

// saveTeamGitSync sets a team workspace's git sync from the team's version
// in the body, and answers it with the team's next version.
func (h *handler) saveTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		var rq view.SaveTeamGitSyncRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ch, err := change(c, ids[0], rq.Version)
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.teamGit.SaveTeamGitSync(ctx, mapper.FromSaveTeamGitSyncRequestViewToEntity(ch, ids[1], rq))
		if err != nil {
			return nil, err
		}
		return mapper.FromGitSyncResponseEntityToHTTPResponse(teamGitSync(rs)), nil
	})
}

// deleteTeamGitSync stops a team workspace's git sync from the team's
// ?version=, and answers the team's next version.
func (h *handler) deleteTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		v, err := h.teamGit.DeleteTeamGitSync(ctx, crud.TeamGitSyncRequest{UserID: ch.UserID, TeamID: ch.TeamID, TeamWorkspaceID: ids[1], Version: ch.Version})
		if err != nil {
			return nil, err
		}
		return mapper.FromTeamVersionToHTTPResponse(v), nil
	})
}
