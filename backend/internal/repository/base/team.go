// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// The team rows are the Teams add-on's store's (backend/addons/teams/teamrepo);
// the repository forwards to it, and these names stand for its own, while
// core's team code moves there.

const (
	ErrAlreadyTeamMember        = teamrepo.ErrAlreadyTeamMember
	ErrInvitationCapReached     = teamrepo.ErrInvitationCapReached
	ErrUserInvitationCapReached = teamrepo.ErrUserInvitationCapReached
	ErrTeamCapReached           = teamrepo.ErrTeamCapReached
	ErrInvitationPending        = teamrepo.ErrInvitationPending
	ErrInvitationNotPending     = teamrepo.ErrInvitationNotPending
)

type (
	TeamVersionConflict    = teamrepo.TeamVersionConflict
	TeamWithCount          = teamrepo.TeamWithCount
	TeamMemberWithUser     = teamrepo.TeamMemberWithUser
	WorkspaceShareWithTeam = teamrepo.WorkspaceShareWithTeam
	TeamWorkspaceRow       = teamrepo.TeamWorkspaceRow
	TeamActivityRow        = teamrepo.TeamActivityRow
	TeamWorkspacePeer      = teamrepo.TeamWorkspacePeer
	TeamTextInUse          = teamrepo.TeamTextInUse
	WorkspaceTeamName      = teamrepo.WorkspaceTeamName
)

const (
	pendingInvitation = teamrepo.PendingInvitation
	sharedWorkspace   = teamrepo.SharedWorkspace
)

var (
	changeTeam          = teamrepo.ChangeTeam
	record              = teamrepo.Record
	member              = teamrepo.Member
	textDetails         = teamrepo.TextDetails
	memberTeamWorkspace = teamrepo.MemberTeamWorkspace
	TeamActivityDetails = teamrepo.TeamActivityDetails
)

// teamRepo is the team rows' store, given the server's lock on an account,
// its team skill rows and the team hooks of every add-on registered, read as
// each change runs.
func teamRepo(conn func(ctx context.Context) *gorm.DB) *teamrepo.Repo {
	return teamrepo.New(conn, teamrepo.Deps{
		LockUser:         LockUser,
		DeleteTeamSkills: deleteTeamSkills,
		DropSkillChoices: dropTeamSkillChoices,
		OptInSkillsOnNow: optInTeamSkillsOnNow,
		TeamDeleting: func(tx *gorm.DB, teamID int64) error {
			return runHooks(hooks.teamDeleting, func(f func(*gorm.DB, int64) error) error { return f(tx, teamID) })
		},
		MemberLeaving: func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
			return runHooks(hooks.memberLeaving, func(f func(*gorm.DB, int64, int64, int64, time.Time) error) error {
				return f(tx, teamID, callerID, userID, at)
			})
		},
		PanoDocUnshared: func(tx *gorm.DB, teamID, docID int64) error {
			return runHooks(hooks.panoDocUnshared, func(f func(*gorm.DB, int64, int64) error) error { return f(tx, teamID, docID) })
		},
		WorkspaceUnshared: func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
			return runHooks(hooks.workspaceUnshared, func(f func(*gorm.DB, int64, int64, int64, time.Time) error) error {
				return f(tx, teamID, workspaceID, userID, at)
			})
		},
	})
}

// LockUser holds the account's row until the transaction ends, as
// changeTeam does a team's, so two requests counting the account's
// invitations across teams run one after the other. An add-on's host
// locks an account with it too.
func LockUser(tx *gorm.DB, userID int64) error {
	res := tx.Exec("UPDATE users SET id = id WHERE id = ?", userID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// first reads the one row tx finds into a T, or ErrNotFound.
func first[T any](tx *gorm.DB) (T, error) {
	var rows []T
	if err := tx.Limit(1).Find(&rows).Error; err != nil {
		var zero T
		return zero, err
	}
	if len(rows) == 0 {
		var zero T
		return zero, ErrNotFound
	}
	return rows[0], nil
}

func (r *repository) CreateTeam(ctx context.Context, team model.Team, first model.TeamMember, maxTeams int64, act model.TeamManagementActivity) error {
	return r.teams.CreateTeam(ctx, team, first, maxTeams, act)
}

func (r *repository) GetTeam(ctx context.Context, id int64) (model.Team, error) {
	return r.teams.GetTeam(ctx, id)
}

func (r *repository) ListTeamsForUser(ctx context.Context, userID int64) ([]TeamWithCount, error) {
	return r.teams.ListTeamsForUser(ctx, userID)
}

func (r *repository) CountTeamMembers(ctx context.Context, teamID int64) (int64, error) {
	return r.teams.CountTeamMembers(ctx, teamID)
}

func (r *repository) RenameTeam(ctx context.Context, teamID, callerID, version int64, name string, act model.TeamManagementActivity) (int64, error) {
	return r.teams.RenameTeam(ctx, teamID, callerID, version, name, act)
}

func (r *repository) DeleteTeam(ctx context.Context, teamID, callerID, version int64, act model.TeamManagementActivity, keep TeamSkillCopies) ([]string, error) {
	return r.teams.DeleteTeam(ctx, teamID, callerID, version, act, func(tx *gorm.DB, at time.Time) error {
		return keepTeamSkills(tx, TeamSkillsLeaving{TeamID: teamID}, keep, at)
	})
}

func (r *repository) GetTeamMember(ctx context.Context, teamID, userID int64) (model.TeamMember, error) {
	return r.teams.GetTeamMember(ctx, teamID, userID)
}

func (r *repository) ListTeamMembers(ctx context.Context, teamID int64) ([]TeamMemberWithUser, error) {
	return r.teams.ListTeamMembers(ctx, teamID)
}

func (r *repository) RemoveTeamMember(ctx context.Context, teamID, callerID, userID, version int64, act model.TeamManagementActivity, deletedID int64, keep TeamSkillCopies) (next int64, deleted bool, blobs []string, err error) {
	return r.teams.RemoveTeamMember(ctx, teamID, callerID, userID, version, act, deletedID, func(tx *gorm.DB, at time.Time) error {
		return keepTeamSkills(tx, TeamSkillsLeaving{TeamID: teamID, UserID: userID}, keep, at)
	})
}

func (r *repository) CreateTeamInvitation(ctx context.Context, inv model.TeamInvitation, version int64, since time.Time, teamLimit, userLimit int64, act model.TeamManagementActivity) (int64, error) {
	return r.teams.CreateTeamInvitation(ctx, inv, version, since, teamLimit, userLimit, act)
}

func (r *repository) ListTeamInvitations(ctx context.Context, teamID int64, now time.Time) ([]model.TeamInvitation, error) {
	return r.teams.ListTeamInvitations(ctx, teamID, now)
}

func (r *repository) ListInvitationsForEmail(ctx context.Context, email string, now time.Time) ([]model.TeamInvitation, error) {
	return r.teams.ListInvitationsForEmail(ctx, email, now)
}

func (r *repository) GetTeamInvitation(ctx context.Context, id int64) (model.TeamInvitation, error) {
	return r.teams.GetTeamInvitation(ctx, id)
}

func (r *repository) GetTeamInvitationByTokenHash(ctx context.Context, tokenHash string) (model.TeamInvitation, error) {
	return r.teams.GetTeamInvitationByTokenHash(ctx, tokenHash)
}

func (r *repository) RevokeTeamInvitation(ctx context.Context, teamID, callerID, version, id int64, act model.TeamManagementActivity) (int64, error) {
	return r.teams.RevokeTeamInvitation(ctx, teamID, callerID, version, id, act)
}

func (r *repository) DeclineTeamInvitation(ctx context.Context, teamID, id int64, act model.TeamManagementActivity) error {
	return r.teams.DeclineTeamInvitation(ctx, teamID, id, act)
}

func (r *repository) AcceptTeamInvitation(ctx context.Context, id int64, m model.TeamMember, now time.Time, maxTeams int64, act model.TeamManagementActivity) error {
	return r.teams.AcceptTeamInvitation(ctx, id, m, now, maxTeams, act)
}

func (r *repository) MarkExpiredTeamInvitations(ctx context.Context, now time.Time, limit int) ([]model.TeamInvitation, error) {
	return r.teams.MarkExpiredTeamInvitations(ctx, now, limit)
}

func (r *repository) SetWorkspaceShare(ctx context.Context, s model.WorkspaceShare, tw model.TeamWorkspace, ids func() int64, version int64, act model.TeamManagementActivity) (WorkspaceShareWithTeam, int64, error) {
	return r.teams.SetWorkspaceShare(ctx, s, tw, ids, version, act)
}

func (r *repository) ListWorkspaceShares(ctx context.Context, workspaceID, userID int64) ([]WorkspaceShareWithTeam, error) {
	return r.teams.ListWorkspaceShares(ctx, workspaceID, userID)
}

func (r *repository) ListWorkspaceTeamNames(ctx context.Context, userID int64) ([]WorkspaceTeamName, error) {
	return r.teams.ListWorkspaceTeamNames(ctx, userID)
}

func (r *repository) DeleteWorkspaceShare(ctx context.Context, workspaceID, teamID, userID, version int64, act model.TeamManagementActivity, keep TeamSkillCopies) (int64, error) {
	return r.teams.DeleteWorkspaceShare(ctx, workspaceID, teamID, userID, version, act, func(tx *gorm.DB, at time.Time) error {
		return keepTeamSkills(tx, TeamSkillsLeaving{TeamID: teamID, WorkspaceID: workspaceID}, keep, at)
	})
}

func (r *repository) ListTeamActivities(ctx context.Context, teamID int64, limit int, before int64) ([]TeamActivityRow, error) {
	return r.teams.ListTeamActivities(ctx, teamID, limit, before)
}

func (r *repository) CanReadWorkspaceInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return r.teams.CanReadWorkspaceInTeam(ctx, userID, teamID, workspaceID)
}

func (r *repository) CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return r.teams.CanReadTasksInTeam(ctx, userID, teamID, workspaceID)
}

func (r *repository) ListTeamWorkspaces(ctx context.Context, teamID int64) ([]TeamWorkspaceRow, error) {
	return r.teams.ListTeamWorkspaces(ctx, teamID)
}

// TeamStore is the Teams add-on's store of the team rows over db, as the
// repository New makes forwards to.
func TeamStore(db dbconn.DBConn) *teamrepo.Repo {
	return teamRepo((&repository{db: db}).conn)
}
