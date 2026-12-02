// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

func FromHTTPRequestToGitSyncRequestEntity(c fiber.Ctx) *entity.GitSyncRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	if workspaceID == 0 {
		return nil
	}
	return &entity.GitSyncRequest{WorkspaceID: workspaceID, Repositories: fiber.Query[bool](c, "repositories")}
}

func FromHTTPRequestToSaveGitSyncRequestEntity(c fiber.Ctx) *entity.SaveGitSyncRequest {
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	var rq view.SaveGitSyncRequest
	if workspaceID == 0 || c.Bind().Body(&rq) != nil {
		return nil
	}
	return &entity.SaveGitSyncRequest{WorkspaceID: workspaceID, Provider: rq.Provider, Repo: rq.Repo, Branch: rq.Branch}
}

func FromGitSyncResponseEntityToHTTPResponse(rs *entity.GitSyncResponse) []byte {
	out := view.GitSyncResponse{
		Version: rs.Version, Enabled: rs.Enabled, Provider: rs.Provider, Repo: rs.Repo, Branch: rs.Branch,
		LastSyncedAt: rs.LastSyncedAt, LastCommit: rs.LastCommit, LastURL: rs.LastURL, LastError: rs.LastError,
	}
	for _, r := range rs.Repositories {
		out.Repositories = append(out.Repositories, view.GitRepository{Provider: r.Provider, Repo: r.Repo})
	}
	payload, _ := json.Marshal(out)
	return payload
}

// FromSaveTeamGitSyncRequestViewToEntity is a member's change of a team
// workspace's git sync.
func FromSaveTeamGitSyncRequestViewToEntity(ch entity.TeamChange, teamWorkspaceID int64, rq view.SaveTeamGitSyncRequest) entity.SaveTeamGitSyncRequest {
	return entity.SaveTeamGitSyncRequest{
		TeamGitSyncRequest: entity.TeamGitSyncRequest{UserID: ch.UserID, TeamID: ch.TeamID, TeamWorkspaceID: teamWorkspaceID, Version: ch.Version},
		Provider:           rq.Provider, Repo: rq.Repo, Branch: rq.Branch,
	}
}
