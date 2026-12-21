// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package teamgit is a team workspace's own git sync, as its team's members
// set it: where its skills are pushed, with the connection of the member
// who saved it. The pushes are teamparts' GitSync.
package teamgit

import (
	"context"
	"errors"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
)

// Controller reads and changes a team workspace's git sync for a member of
// its team; addon.ErrNotFound for anyone else, and a change from a version
// another change replaced is a *teamentity.TeamVersionError.
type Controller interface {
	GetTeamGitSync(ctx context.Context, req teamentity.TeamGitSyncRequest) (*teamentity.TeamGitSync, error)
	// SaveTeamGitSync is a member setting the team workspace's target,
	// pushed with their own connection from now on, and queues its first
	// push.
	SaveTeamGitSync(ctx context.Context, req teamentity.SaveTeamGitSyncRequest) (*teamentity.TeamGitSync, error)
	// DeleteTeamGitSync stops it, and answers the team's next version.
	DeleteTeamGitSync(ctx context.Context, req teamentity.TeamGitSyncRequest) (int64, error)
}

// Store is what a team workspace's git sync reads and changes: teamrepo's.
type Store interface {
	GetTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID int64) (*teammodel.TeamWorkspaceGitSync, error)
	SaveTeamWorkspaceGitSync(ctx context.Context, row teammodel.TeamWorkspaceGitSync, version int64, act teammodel.TeamManagementActivity) (int64, error)
	DeleteTeamWorkspaceGitSync(ctx context.Context, userID, teamID, teamWorkspaceID, version int64, act teammodel.TeamManagementActivity) (int64, error)
}

// Params is what the controller is made of; the functions are the
// addon.Host's of the same names.
type Params struct {
	Store           Store
	NextID          func() int64
	GitTarget       func(provider, repo, branch string) (string, string, error)
	GitRepositories func(ctx context.Context, userID int64) []addon.GitRepository
	GitSyncChanged  func(ctx context.Context, userID int64)
	Count           func(ctx context.Context, c addon.Count)
}

type controller struct{ p Params }

// New is the controller over p.
func New(p Params) Controller { return &controller{p: p} }

func (c *controller) GetTeamGitSync(ctx context.Context, req teamentity.TeamGitSyncRequest) (*teamentity.TeamGitSync, error) {
	row, err := c.p.Store.GetTeamWorkspaceGitSync(ctx, req.UserID, req.TeamID, req.TeamWorkspaceID)
	if err != nil {
		return nil, err
	}
	out := &teamentity.TeamGitSync{}
	if row != nil {
		out = syncOf(*row)
	}
	// A member pushes with their own connection, so the list is theirs.
	if req.Repositories {
		out.Repositories = c.p.GitRepositories(ctx, req.UserID)
	}
	return out, nil
}

func (c *controller) SaveTeamGitSync(ctx context.Context, req teamentity.SaveTeamGitSyncRequest) (*teamentity.TeamGitSync, error) {
	repo, branch, err := c.p.GitTarget(req.Provider, req.Repo, req.Branch)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	row := teammodel.TeamWorkspaceGitSync{
		ID: c.p.NextID(), CreatedAt: now, UpdatedAt: now, TeamID: req.TeamID, TeamWorkspaceID: req.TeamWorkspaceID,
		UserID: req.UserID, Provider: req.Provider, Repo: repo, Branch: branch,
	}
	next, err := c.p.Store.SaveTeamWorkspaceGitSync(ctx, row, req.Version, teammodel.TeamManagementActivity{ID: c.p.NextID(), CreatedAt: now})
	if err != nil {
		return nil, changeErr(err)
	}
	auditedFor(ctx, teamentity.AuditTeamWorkspaceGitSyncSave, req.UserID).Str("team_id", monoflake.ID(req.TeamID).String()).
		Str("team_workspace_id", monoflake.ID(req.TeamWorkspaceID).String()).Str("provider", row.Provider).Msg("team git sync set")
	c.p.Count(ctx, addon.Count{Action: teamentity.CountTeamGitSyncSave, UserID: req.UserID, Actor: "human"})
	c.p.GitSyncChanged(ctx, req.UserID)
	out := syncOf(row)
	out.Version = next
	return out, nil
}

func (c *controller) DeleteTeamGitSync(ctx context.Context, req teamentity.TeamGitSyncRequest) (int64, error) {
	next, err := c.p.Store.DeleteTeamWorkspaceGitSync(ctx, req.UserID, req.TeamID, req.TeamWorkspaceID, req.Version,
		teammodel.TeamManagementActivity{ID: c.p.NextID(), CreatedAt: time.Now()})
	if err != nil {
		return next, changeErr(err)
	}
	auditedFor(ctx, teamentity.AuditTeamWorkspaceGitSyncDelete, req.UserID).Str("team_id", monoflake.ID(req.TeamID).String()).
		Str("team_workspace_id", monoflake.ID(req.TeamWorkspaceID).String()).Msg("team git sync removed")
	return next, nil
}

func syncOf(t teammodel.TeamWorkspaceGitSync) *teamentity.TeamGitSync {
	return &teamentity.TeamGitSync{
		Enabled: true, Provider: t.Provider, Repo: t.Repo, Branch: t.Branch,
		LastSyncedAt: t.LastSyncedAt, LastCommit: t.LastCommit, LastURL: t.LastURL, LastError: t.LastError,
	}
}

// changeErr is a change refused on the team's version answered as the team
// routes answer it, with the version it is at.
func changeErr(err error) error {
	var vc *teamrepo.TeamVersionConflict
	if errors.As(err, &vc) {
		return &teamentity.TeamVersionError{Version: vc.Current}
	}
	return err
}

// auditedFor starts the audit line of a, by userID when the request's audit
// client names no one.
func auditedFor(ctx context.Context, a audit.Action, userID int64) *zerolog.Event {
	if c, ok := audit.ClientFromContext(ctx); ok && c.UserID != "" {
		return audit.SuccessFromContext(ctx, a)
	}
	return audit.SuccessFromContext(ctx, a).Str("user_id", monoflake.ID(userID).String())
}
