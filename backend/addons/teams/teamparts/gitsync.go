// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamparts

import (
	"context"
	"errors"
	"net/http"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// GitRepository is what a team's part in Git Sync reads and records.
type GitRepository interface {
	ListTeamSharedWorkspaces(ctx context.Context, userID int64) ([]int64, error)
	ListWorkspaceTeamSkills(ctx context.Context, workspaceID int64, q string, onlyOn bool) ([]teamrepo.SkillRow, error)
	ListTeamWorkspaceGitSyncs(ctx context.Context, userID int64) ([]teammodel.TeamWorkspaceGitSync, error)
	ListTeamWorkspaceSkills(ctx context.Context, userID, teamID, teamWorkspaceID int64) ([]teamrepo.SkillRow, error)
	RecordTeamWorkspaceGitSync(ctx context.Context, row teammodel.TeamWorkspaceGitSync) error
	ListFailedTeamGitSyncAccounts(ctx context.Context) ([]int64, error)
	HasFailedTeamGitSync(ctx context.Context, userID int64) (bool, error)
}

// The words of a team workspace's sync.
const (
	gitDescription = "Skills of an AgentRQ team workspace, pushed by its git sync."
	gitMessage     = "Sync team skills from AgentRQ"
	gitNotMember   = "the member who set this sync is no longer in the team: save it again to push with your own connection"
)

// GitSync is the teams' part in Git Sync: a member's change pushes the
// syncs of the workspaces shared with their teams too; a workspace's push
// has the team skills it is opted into, under skills/<team workspace id>;
// and a team workspace's own sync pushes its skills into that folder too,
// as the member who set it. pushed tells of each push of a team
// workspace's own sync, by the member who set it, and its outcome:
// addon.GitPushSuccess or addon.GitPushFailed. files are a team skill's
// files as a push writes them.
func GitSync(repo GitRepository, files func(ctx context.Context, skillID int64) ([]addon.SkillFile, error),
	pushed func(ctx context.Context, userID, teamID int64, outcome string)) *addon.GitSync {
	return &addon.GitSync{
		Workspaces: repo.ListTeamSharedWorkspaces,
		Skills: func(ctx context.Context, _, workspaceID int64) ([]addon.GitSkill, error) {
			rows, err := repo.ListWorkspaceTeamSkills(ctx, workspaceID, "", true)
			if err != nil {
				return nil, err
			}
			out := make([]addon.GitSkill, 0, len(rows))
			taken := map[string]bool{}
			for _, t := range rows {
				// Two team workspaces of one team with a skill of one name: the first.
				key := monoflake.ID(t.TeamID).String() + "/" + t.Name
				if !taken[key] {
					taken[key] = true
					out = append(out, gitSkill(t, files))
				}
			}
			return out, nil
		},
		Targets: func(ctx context.Context, userID int64) ([]addon.GitTarget, error) {
			rows, err := repo.ListTeamWorkspaceGitSyncs(ctx, userID)
			if err != nil {
				return nil, err
			}
			out := make([]addon.GitTarget, len(rows))
			for i, r := range rows {
				out[i] = addon.GitTarget{
					ID: r.ID, Group: r.TeamID, Scope: r.TeamWorkspaceID, UserID: r.UserID,
					Provider: r.Provider, Repo: r.Repo, Branch: r.Branch,
					ClaimID: monoflake.ID(r.TeamWorkspaceID).String(), Description: gitDescription, Message: gitMessage,
					Digest: r.Digest, LastSyncedAt: r.LastSyncedAt, LastCommit: r.LastCommit, LastURL: r.LastURL, LastError: r.LastError,
				}
			}
			return out, nil
		},
		Snapshot: func(ctx context.Context, t addon.GitTarget) ([]addon.GitSkill, error) {
			rows, err := repo.ListTeamWorkspaceSkills(ctx, t.UserID, t.Group, t.Scope)
			if errors.Is(err, addon.ErrNotFound) {
				return nil, &addon.Refusal{Status: http.StatusUnprocessableEntity, Message: gitNotMember}
			}
			if err != nil {
				return nil, err
			}
			out := make([]addon.GitSkill, len(rows))
			for i, r := range rows {
				out[i] = gitSkill(r, files)
			}
			return out, nil
		},
		Record: func(ctx context.Context, t addon.GitTarget) error {
			return repo.RecordTeamWorkspaceGitSync(ctx, teammodel.TeamWorkspaceGitSync{
				ID: t.ID, TeamID: t.Group, TeamWorkspaceID: t.Scope, UserID: t.UserID,
				Provider: t.Provider, Repo: t.Repo, Branch: t.Branch, Digest: t.Digest,
				LastSyncedAt: t.LastSyncedAt, LastCommit: t.LastCommit, LastURL: t.LastURL, LastError: t.LastError,
			})
		},
		Pushed: func(ctx context.Context, t addon.GitTarget, outcome string) {
			pushed(ctx, t.UserID, t.Group, outcome)
		},
		Failed:    repo.ListFailedTeamGitSyncAccounts,
		HasFailed: repo.HasFailedTeamGitSync,
	}
}

// gitSkill is a team workspace's skill as a push writes it: in its team
// workspace's folder, not its team's, since two team workspaces of one
// team can each have a skill of one name, which would overwrite each
// other. Its files are the team's, read by files.
func gitSkill(t teamrepo.SkillRow, files func(ctx context.Context, skillID int64) ([]addon.SkillFile, error)) addon.GitSkill {
	id := t.ID
	return addon.GitSkill{
		Folder: monoflake.ID(t.TeamWorkspaceID).String(), Name: t.Name,
		ID: id, UpdatedAt: t.UpdatedAt, FileCount: t.FileCount, TotalBytes: t.TotalBytes,
		Files: func(ctx context.Context) ([]addon.SkillFile, error) { return files(ctx, id) },
	}
}
