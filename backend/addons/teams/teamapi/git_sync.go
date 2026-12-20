// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
)

type (
	// SaveTeamGitSyncRequest is where a team workspace's skills are pushed,
	// from the team's version.
	SaveTeamGitSyncRequest struct {
		Version  int64  `json:"version"`
		Provider string `json:"provider"`
		Repo     string `json:"repo"`
		Branch   string `json:"branch"`
	}

	// GitSyncResponse is a team workspace's git sync, and how its last push
	// went; after one is saved, the team's version. It is a workspace's git
	// sync as the server answers it, field for field.
	GitSyncResponse struct {
		Version      int64      `json:"version,omitempty"`
		Enabled      bool       `json:"enabled"`
		Provider     string     `json:"provider,omitempty"`
		Repo         string     `json:"repo,omitempty"`
		Branch       string     `json:"branch,omitempty"`
		LastSyncedAt *time.Time `json:"lastSyncedAt,omitempty"`
		LastCommit   string     `json:"lastCommit,omitempty"`
		LastURL      string     `json:"lastUrl,omitempty"`
		LastError    string     `json:"lastError,omitempty"`
		// Repositories are there when the read asked for them with
		// ?repositories=true.
		Repositories []GitRepository `json:"repositories,omitempty"`
	}

	// GitRepository is a GitHub repository or GitLab project the reader's
	// connections can push to.
	GitRepository struct {
		Provider string `json:"provider"`
		Repo     string `json:"repo"`
	}
)

// FromTeamGitSyncEntityToHTTPResponse renders a team workspace's git sync as
// a workspace's is rendered.
func FromTeamGitSyncEntityToHTTPResponse(t *teamentity.TeamGitSync) []byte {
	out := GitSyncResponse{
		Version: t.Version, Enabled: t.Enabled, Provider: t.Provider, Repo: t.Repo, Branch: t.Branch,
		LastSyncedAt: t.LastSyncedAt, LastCommit: t.LastCommit, LastURL: t.LastURL, LastError: t.LastError,
	}
	for _, r := range t.Repositories {
		out.Repositories = append(out.Repositories, GitRepository{Provider: r.Provider, Repo: r.Repo})
	}
	b, _ := json.Marshal(out)
	return b
}

// FromSaveTeamGitSyncRequestViewToEntity is a member's change of a team
// workspace's git sync.
func FromSaveTeamGitSyncRequestViewToEntity(ch teamentity.TeamChange, teamWorkspaceID int64, rq SaveTeamGitSyncRequest) teamentity.SaveTeamGitSyncRequest {
	return teamentity.SaveTeamGitSyncRequest{
		TeamGitSyncRequest: teamentity.TeamGitSyncRequest{UserID: ch.UserID, TeamID: ch.TeamID, TeamWorkspaceID: teamWorkspaceID, Version: ch.Version},
		Provider:           rq.Provider, Repo: rq.Repo, Branch: rq.Branch,
	}
}

// registerTeamGitSyncRoutes serve where a team workspace's skills are
// pushed, on GitHub or GitLab.
func (h *handler) registerTeamGitSyncRoutes(router fiber.Router) {
	t := router.Group("/teams/:teamId/team-workspaces/:teamWorkspaceId/git-sync")
	t.Get("", h.getTeamGitSync())
	t.Put("", h.saveTeamGitSync())
	t.Delete("", h.deleteTeamGitSync())
}

// getTeamGitSync answers a team workspace's git sync to a member of its
// team, and 404 to anyone else.
func (h *handler) getTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := h.p.Request(c)
		defer cancel()
		rs, err := h.p.Git.GetTeamGitSync(ctx, teamentity.TeamGitSyncRequest{
			UserID: h.userID(c), TeamID: ids[0], TeamWorkspaceID: ids[1], Repositories: fiber.Query[bool](c, "repositories"),
		})
		if err != nil {
			return nil, err
		}
		return FromTeamGitSyncEntityToHTTPResponse(rs), nil
	})
}

// saveTeamGitSync sets a team workspace's git sync from the team's version
// in the body, and answers it with the team's next version.
func (h *handler) saveTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		var rq SaveTeamGitSyncRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ch, err := h.change(c, ids[0], rq.Version)
		if err != nil {
			return nil, err
		}
		ctx, cancel := h.p.Request(c)
		defer cancel()
		rs, err := h.p.Git.SaveTeamGitSync(ctx, FromSaveTeamGitSyncRequestViewToEntity(ch, ids[1], rq))
		if err != nil {
			return nil, err
		}
		return FromTeamGitSyncEntityToHTTPResponse(rs), nil
	})
}

// deleteTeamGitSync stops a team workspace's git sync from the team's
// ?version=, and answers the team's next version.
func (h *handler) deleteTeamGitSync() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := h.queryChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := h.p.Request(c)
		defer cancel()
		v, err := h.p.Git.DeleteTeamGitSync(ctx, teamentity.TeamGitSyncRequest{UserID: ch.UserID, TeamID: ch.TeamID, TeamWorkspaceID: ids[1], Version: ch.Version})
		if err != nil {
			return nil, err
		}
		return FromTeamVersionToHTTPResponse(v), nil
	})
}
