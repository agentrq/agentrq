// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// teamStore is the Teams add-on's store of the team rows over db, as the
// server builds it for Teams: on the server's lock on an account, and the
// team hooks of every add-on registered, read as each change runs.
func teamStore(db dbconn.DBConn) *teamrepo.Repo {
	all := base.Hooks()
	return teamrepo.New(func(ctx context.Context) *gorm.DB { return db.Conn(ctx).WithContext(ctx) }, teamrepo.Deps{
		LockUser:          base.LockUser,
		TeamDeleting:      all.TeamDeleting,
		MemberLeaving:     all.MemberLeaving,
		WorkspaceUnshared: all.WorkspaceUnshared,
		PanoDocUnshared:   all.PanoDocUnshared,
	})
}

// teamPartsRepo is what the Teams add-on's parts read, as a test gives it:
// the addresses with open invitations and the teams each workspace is
// shared with, for the account and time asked, or err.
type teamPartsRepo struct {
	at     time.Time
	userID int64
	emails []string
	names  []teamrepo.WorkspaceTeamName
	err    error
}

func (r teamPartsRepo) InvitedEmails(_ context.Context, now time.Time) ([]string, error) {
	if !now.Equal(r.at) {
		return nil, nil
	}
	return r.emails, r.err
}

func (r teamPartsRepo) ListWorkspaceTeamNames(_ context.Context, userID int64) ([]teamrepo.WorkspaceTeamName, error) {
	if userID != r.userID {
		return nil, nil
	}
	return r.names, r.err
}

func (r teamPartsRepo) ListWorkspaceTeamTexts(context.Context, int64) ([]teamrepo.TeamWorkspaceTexts, error) {
	return nil, r.err
}

func (r teamPartsRepo) SharedPanoDocOwner(context.Context, int64, int64) (teamrepo.PanoDocOwner, error) {
	return teamrepo.PanoDocOwner{}, r.err
}

func (r teamPartsRepo) ListTeamPeerWorkspaces(context.Context, int64) ([]teamrepo.TeamWorkspacePeer, error) {
	return nil, r.err
}

func (r teamPartsRepo) ListMemoryExclusions(context.Context, int64, int64) ([]int64, error) {
	return nil, r.err
}

func (r teamPartsRepo) CanReadWorkspaceInTeam(context.Context, int64, int64, int64) (bool, error) {
	return false, r.err
}
