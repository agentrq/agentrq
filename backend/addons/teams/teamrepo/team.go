// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
)

const (
	// ErrAlreadyTeamMember is an address whose account is already in the team.
	ErrAlreadyTeamMember err = "an account with the address is already in the team"
	// ErrInvitationCapReached is a team that created its most invitations in
	// the window.
	ErrInvitationCapReached err = "the team's invitation cap is reached"
	// ErrUserInvitationCapReached is an inviter who created their most
	// invitations in the window, across every team.
	ErrUserInvitationCapReached err = "the inviter's invitation cap is reached"
	// ErrTeamCapReached is an account already in the most teams one account
	// may be in.
	ErrTeamCapReached err = "the account's team cap is reached"
	// ErrInvitationPending is an address the team already has a pending
	// invitation for.
	ErrInvitationPending err = "a pending invitation for the address exists"
	// ErrInvitationNotPending is an invitation already accepted, revoked or
	// expired, or one whose inviter has left the team.
	ErrInvitationNotPending err = "invitation no longer pending"
)

// TeamVersionConflict is a team change made from a version another change
// has replaced. Current is the team's version now.
type TeamVersionConflict struct {
	Current int64
}

func (e *TeamVersionConflict) Error() string {
	return fmt.Sprintf("the team changed: it is at version %d", e.Current)
}

// TeamWithCount is a team and how many members it has.
type TeamWithCount struct {
	teammodel.Team
	MemberCount int64
}

// TeamMemberWithUser is a member with their account's name, email and
// picture.
type TeamMemberWithUser struct {
	teammodel.TeamMember
	Name    string
	Email   string
	Picture string
}

// WorkspaceShareWithTeam is a share with its team's name.
type WorkspaceShareWithTeam struct {
	teammodel.WorkspaceShare
	TeamName string
}

// TeamWorkspaceRow is a workspace a team may read, with its owner and the
// team workspace it shows in, by id and name: its own share's, or its
// parent's for a fork.
type TeamWorkspaceRow struct {
	ID              int64
	Name            string
	ForkOfID        int64
	UserID          int64
	TeamWorkspaceID int64
	SharedName      string
	OwnerName       string
	OwnerPicture    string
	HideTasks       bool
}

// TeamActivityRow is a team's activity with its actor's and its target's
// names and pictures, empty for an account that is gone.
type TeamActivityRow struct {
	teammodel.TeamManagementActivity
	ActorName     string
	ActorPicture  string
	TargetName    string
	TargetPicture string
}

// TeamWorkspacePeer is a workspace shared with a team, and its owner's name
// and picture.
type TeamWorkspacePeer struct {
	TeamID          int64
	TeamWorkspaceID int64
	WorkspaceID     int64
	UserID          int64
	Name            string
	OwnerName       string
	OwnerPicture    string
}

// PendingInvitation is an invitation neither accepted nor revoked; it may
// have expired.
const PendingInvitation = "accepted_at IS NULL AND revoked_at IS NULL"

// InvitedEmails are the addresses, lowercase as invitations keep them, with
// an open team invitation at now: the seats team invitations hold.
func (r *Repo) InvitedEmails(ctx context.Context, now time.Time) ([]string, error) {
	var emails []string
	err := r.conn(ctx).Model(&teammodel.TeamInvitation{}).
		Where("expires_at > ? AND "+PendingInvitation, now).
		Distinct("email").Order("email").Pluck("email", &emails).Error
	return emails, err
}

// changeTeam moves the team from version to the next, as the first
// statement of a team change, and returns the new version. The UPDATE holds
// the team's row until the transaction ends (Postgres's row lock, SQLite's
// write lock), so whatever the change reads next, such as the caller's
// membership or the invitations to count, no other change alters meanwhile.
// addon.ErrNotFound when the team is gone or the caller is not in it, whatever
// the version: a stranger learns nothing. *TeamVersionConflict when another
// change landed first.
func ChangeTeam(tx *gorm.DB, teamID, callerID, version int64, at time.Time) (int64, error) {
	res := tx.Exec("UPDATE addon_teams_teams SET version = version + 1, updated_at = ? WHERE id = ? AND version = ?", at, teamID, version)
	if res.Error != nil {
		return 0, res.Error
	}
	if _, err := Member(tx, teamID, callerID); err != nil {
		return 0, err
	}
	if res.RowsAffected == 0 {
		t, err := first[teammodel.Team](tx.Where("id = ?", teamID))
		if err != nil {
			return 0, err
		}
		return 0, &TeamVersionConflict{Current: t.Version}
	}
	return version + 1, nil
}

// bumpTeam moves the team to its next version, whichever it is, for a
// change made by someone who never loaded it: an invitee accepting or
// declining. It holds the team's row as changeTeam does. addon.ErrNotFound when
// the team is gone.
func bumpTeam(tx *gorm.DB, teamID int64, at time.Time) error {
	res := tx.Exec("UPDATE addon_teams_teams SET version = version + 1, updated_at = ? WHERE id = ?", at, teamID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return nil
}

// LockTeam holds the team's row until tx ends, as changeTeam does, without
// moving its version: for a change of another add-on's that must not race
// a team change, which leaves the team's members and clients as they are.
// addon.ErrNotFound when the team is gone.
func LockTeam(tx *gorm.DB, teamID int64) error {
	res := tx.Exec("UPDATE addon_teams_teams SET id = id WHERE id = ?", teamID)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return addon.ErrNotFound
	}
	return nil
}

// roomForTeam is ErrTeamCapReached when the account is in maxTeams teams or
// more; 0 is no cap. It locks the account's row first, so two requests
// adding the account to teams at once count one after the other.
func (r *Repo) roomForTeam(tx *gorm.DB, userID, maxTeams int64) error {
	if maxTeams <= 0 {
		return nil
	}
	if err := r.deps.LockUser(tx, userID); err != nil {
		return err
	}
	var n int64
	if err := tx.Model(&teammodel.TeamMember{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		return err
	}
	if n >= maxTeams {
		return ErrTeamCapReached
	}
	return nil
}

// first reads the one row tx finds into a T, or addon.ErrNotFound.
func first[T any](tx *gorm.DB) (T, error) {
	var rows []T
	if err := tx.Limit(1).Find(&rows).Error; err != nil {
		var zero T
		return zero, err
	}
	if len(rows) == 0 {
		var zero T
		return zero, addon.ErrNotFound
	}
	return rows[0], nil
}

// TeamActivityDetails is an activity's details as stored: a JSON object.
func TeamActivityDetails(v map[string]string) string {
	if len(v) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// record writes the activity of a change, in the change's transaction.
func Record(tx *gorm.DB, act teammodel.TeamManagementActivity) error {
	if act.Details == "" {
		act.Details = "{}"
	}
	return tx.Create(&act).Error
}

// CreateTeam stores a team at version 1, its first member and the activity.
// ErrTeamCapReached when that member is already in maxTeams teams (0 is no
// cap).
func (r *Repo) CreateTeam(ctx context.Context, team teammodel.Team, first teammodel.TeamMember, maxTeams int64, act teammodel.TeamManagementActivity) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := r.roomForTeam(tx, first.UserID, maxTeams); err != nil {
			return err
		}
		team.Version = 1
		if err := tx.Create(&team).Error; err != nil {
			return err
		}
		if err := tx.Create(&first).Error; err != nil {
			return err
		}
		act.TeamID, act.Action = team.ID, teammodel.TeamActivityTeamCreated
		return Record(tx, act)
	})
}

func (r *Repo) GetTeam(ctx context.Context, id int64) (teammodel.Team, error) {
	return first[teammodel.Team](r.conn(ctx).Where("id = ?", id))
}

// ListTeamsForUser returns the teams the user is in, by name.
func (r *Repo) ListTeamsForUser(ctx context.Context, userID int64) ([]TeamWithCount, error) {
	rows := []TeamWithCount{}
	err := r.conn(ctx).Model(&teammodel.Team{}).
		Select("addon_teams_teams.id, addon_teams_teams.created_at, addon_teams_teams.updated_at, addon_teams_teams.name, addon_teams_teams.version, "+
			"(SELECT COUNT(*) FROM addon_teams_members AS all_members WHERE all_members.team_id = addon_teams_teams.id) AS member_count").
		Joins("JOIN addon_teams_members ON addon_teams_members.team_id = addon_teams_teams.id").
		Where("addon_teams_members.user_id = ?", userID).
		Order("addon_teams_teams.name ASC, addon_teams_teams.id ASC").
		Scan(&rows).Error
	return rows, err
}

func (r *Repo) CountTeamMembers(ctx context.Context, teamID int64) (int64, error) {
	var n int64
	err := r.conn(ctx).Model(&teammodel.TeamMember{}).Where("team_id = ?", teamID).Count(&n).Error
	return n, err
}

// RenameTeam renames the team from version, as a member, recording the old
// and the new name, and returns the new version.
func (r *Repo) RenameTeam(ctx context.Context, teamID, callerID, version int64, name string, act teammodel.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		t, err := first[teammodel.Team](tx.Where("id = ?", teamID))
		if err != nil {
			return err
		}
		if err := tx.Model(&teammodel.Team{}).Where("id = ?", teamID).Updates(map[string]any{"name": name}).Error; err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action = teamID, callerID, teammodel.TeamActivityTeamRenamed
		act.Details = TeamActivityDetails(map[string]string{"from": t.Name, "to": name})
		return Record(tx, act)
	})
	return next, err
}

// dropStaleExclusions deletes the memory exclusions between any of the users
// and someone they no longer share a team with, so a teammate who comes back
// starts included. Run it after the memberships are gone.
func dropStaleExclusions(tx *gorm.DB, userIDs []int64) error {
	if len(userIDs) == 0 {
		return nil
	}
	return tx.Where("(user_id IN ? OR excluded_user_id IN ?) AND NOT EXISTS ("+
		"SELECT 1 FROM addon_teams_members AS a JOIN addon_teams_members AS b ON b.team_id = a.team_id "+
		"WHERE a.user_id = addon_teams_memory_exclusions.user_id AND b.user_id = addon_teams_memory_exclusions.excluded_user_id)", userIDs, userIDs).
		Delete(&teammodel.MemoryExclusion{}).Error
}

// deleteTeamRows deletes a team with its members, invitations, team
// workspaces and shares of workspaces and Pano docs,
// and the memory exclusions between members who share no other team, and
// records it. Its activities stay.
func (r *Repo) deleteTeamRows(tx *gorm.DB, teamID int64, act teammodel.TeamManagementActivity) ([]string, error) {
	t, err := first[teammodel.Team](tx.Where("id = ?", teamID))
	if err != nil {
		return nil, err
	}
	var members []int64
	if err := tx.Model(&teammodel.TeamMember{}).Where("team_id = ?", teamID).Pluck("user_id", &members).Error; err != nil {
		return nil, err
	}
	blobs, err := deleteTeamSkills(tx, teamID)
	if err != nil {
		return nil, err
	}
	if err := r.deps.TeamDeleting(tx, teamID); err != nil {
		return nil, err
	}
	for _, m := range []any{&teammodel.TeamMember{}, &teammodel.TeamInvitation{}, &teammodel.WorkspaceShare{}, &teammodel.PanoDocShare{}, &teammodel.TeamWorkspaceGitSync{}, &teammodel.TeamWorkspace{}} {
		if err := tx.Where("team_id = ?", teamID).Delete(m).Error; err != nil {
			return nil, err
		}
	}
	if err := dropStaleExclusions(tx, members); err != nil {
		return nil, err
	}
	if err := tx.Where("id = ?", teamID).Delete(&teammodel.Team{}).Error; err != nil {
		return nil, err
	}
	act.TeamID, act.Action = teamID, teammodel.TeamActivityTeamDeleted
	act.Details = TeamActivityDetails(map[string]string{"name": t.Name})
	return blobs, Record(tx, act)
}

// DeleteTeam deletes a team from version, as a member, with its members,
// invitations, shares and skills, once every member has keep's copies of
// the team skills their workspaces are opted into. It returns the team
// skills' blobs, to purge once it has committed.
func (r *Repo) DeleteTeam(ctx context.Context, teamID, callerID, version int64, act teammodel.TeamManagementActivity, keep func(tx *gorm.DB, at time.Time) error) ([]string, error) {
	var blobs []string
	err := r.change(ctx, func(tx *gorm.DB) error {
		if _, err := ChangeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		if err := keep(tx, act.CreatedAt); err != nil {
			return err
		}
		act.ActorUserID = callerID
		var err error
		blobs, err = r.deleteTeamRows(tx, teamID, act)
		return err
	})
	if err != nil {
		return nil, err
	}
	return blobs, nil
}

func (r *Repo) GetTeamMember(ctx context.Context, teamID, userID int64) (teammodel.TeamMember, error) {
	return Member(r.conn(ctx), teamID, userID)
}

// ListTeamMembers returns a team's members, the earliest to join first.
func (r *Repo) ListTeamMembers(ctx context.Context, teamID int64) ([]TeamMemberWithUser, error) {
	rows := []TeamMemberWithUser{}
	err := r.conn(ctx).Model(&teammodel.TeamMember{}).
		Select("addon_teams_members.id, addon_teams_members.created_at, addon_teams_members.updated_at, addon_teams_members.team_id, "+
			"addon_teams_members.user_id, users.name, users.email, users.picture").
		Joins("LEFT JOIN users ON users.id = addon_teams_members.user_id").
		Where("addon_teams_members.team_id = ?", teamID).
		Order("addon_teams_members.created_at ASC, addon_teams_members.id ASC").
		Scan(&rows).Error
	return rows, err
}

// teamHasMemberWithEmail reports whether an account with the email, in any
// case, is in the team.
func teamHasMemberWithEmail(tx *gorm.DB, teamID int64, email string) (bool, error) {
	var n int64
	err := tx.Model(&teammodel.TeamMember{}).
		Joins("JOIN users ON users.id = addon_teams_members.user_id").
		Where("addon_teams_members.team_id = ? AND lower(users.email) = ?", teamID, strings.ToLower(email)).
		Count(&n).Error
	return n > 0, err
}

// member is the user's membership of the team; addon.ErrNotFound when they are
// not in it.
func Member(tx *gorm.DB, teamID, userID int64) (teammodel.TeamMember, error) {
	return first[teammodel.TeamMember](tx.Where("team_id = ? AND user_id = ?", teamID, userID))
}

// RemoveTeamMember is the caller, from version, removing a member, or leaving
// when the member is the caller, and unsharing the member's workspaces and
// Pano docs from the team, and dropping the memory exclusions between the member and anyone
// they no longer share a team with. The last member to go deletes the team (deleted), recorded as
// activity deletedID. addon.ErrNotFound when the caller or the member is not in
// the team.
func (r *Repo) RemoveTeamMember(ctx context.Context, teamID, callerID, userID, version int64, act teammodel.TeamManagementActivity, deletedID int64, keep func(tx *gorm.DB, at time.Time) error) (next int64, deleted bool, blobs []string, err error) {
	err = r.change(ctx, func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		m, err := Member(tx, teamID, userID)
		if err != nil {
			return err
		}
		if err := keep(tx, act.CreatedAt); err != nil {
			return err
		}
		if err := tx.Where("id = ?", m.ID).Delete(&teammodel.TeamMember{}).Error; err != nil {
			return err
		}
		if err := r.deps.MemberLeaving(tx, teamID, callerID, userID, act.CreatedAt); err != nil {
			return err
		}
		var shared []int64
		if err := tx.Model(&teammodel.WorkspaceShare{}).Where("team_id = ? AND user_id = ?", teamID, userID).Pluck("workspace_id", &shared).Error; err != nil {
			return err
		}
		if err := dropTeamSkillChoices(tx, teamID, shared); err != nil {
			return err
		}
		if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).Delete(&teammodel.WorkspaceShare{}).Error; err != nil {
			return err
		}
		if err := tx.Where("team_id = ? AND user_id = ?", teamID, userID).Delete(&teammodel.PanoDocShare{}).Error; err != nil {
			return err
		}
		if err := dropStaleExclusions(tx, []int64{userID}); err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action = teamID, callerID, teammodel.TeamActivityMemberLeft
		if userID != callerID {
			act.Action, act.TargetUserID = teammodel.TeamActivityMemberRemoved, &userID
		}
		if err := Record(tx, act); err != nil {
			return err
		}
		var left int64
		if err := tx.Model(&teammodel.TeamMember{}).Where("team_id = ?", teamID).Count(&left).Error; err != nil {
			return err
		}
		if left > 0 {
			return nil
		}
		deleted = true
		act.ID, act.TargetUserID = deletedID, nil
		blobs, err = r.deleteTeamRows(tx, teamID, act)
		return err
	})
	if err != nil {
		return 0, false, nil, err
	}
	return next, deleted, blobs, nil
}

// CreateTeamInvitation stores an invitation from version, as the inviter, a
// member, unless the team already has a member with the address
// (ErrAlreadyTeamMember), the team created teamLimit or more since `since`
// (ErrInvitationCapReached), or its inviter created userLimit or more in any
// team (ErrUserInvitationCapReached; 0 is no such cap), counting revoked
// ones, or the team has a live pending one for the address
// (ErrInvitationPending). An expired pending one for the address is revoked
// first. The team, and the inviter when userLimit is set, stay locked from
// the checks and counts to the insert, so requests at once cannot pass a
// cap or invite an existing member together.
func (r *Repo) CreateTeamInvitation(ctx context.Context, inv teammodel.TeamInvitation, version int64, since time.Time, teamLimit, userLimit int64, act teammodel.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, inv.TeamID, inv.InvitedBy, version, inv.CreatedAt); err != nil {
			return err
		}
		in, err := teamHasMemberWithEmail(tx, inv.TeamID, inv.Email)
		if err != nil {
			return err
		}
		if in {
			return ErrAlreadyTeamMember
		}
		var n int64
		if err := tx.Model(&teammodel.TeamInvitation{}).Where("team_id = ? AND created_at > ?", inv.TeamID, since).Count(&n).Error; err != nil {
			return err
		}
		if n >= teamLimit {
			return ErrInvitationCapReached
		}
		if userLimit > 0 {
			if err := r.deps.LockUser(tx, inv.InvitedBy); err != nil {
				return err
			}
			if err := tx.Model(&teammodel.TeamInvitation{}).Where("invited_by = ? AND created_at > ?", inv.InvitedBy, since).Count(&n).Error; err != nil {
				return err
			}
			if n >= userLimit {
				return ErrUserInvitationCapReached
			}
		}
		err = tx.Model(&teammodel.TeamInvitation{}).
			Where("team_id = ? AND email = ? AND expires_at <= ? AND "+PendingInvitation, inv.TeamID, inv.Email, inv.CreatedAt).
			Update("revoked_at", inv.CreatedAt).Error
		if err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&inv)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrInvitationPending
		}
		act.TeamID, act.ActorUserID, act.Action, act.TargetEmail = inv.TeamID, inv.InvitedBy, teammodel.TeamActivityMemberInvited, &inv.Email
		return Record(tx, act)
	})
	return next, err
}

// ListTeamInvitations returns a team's invitations still open at now, newest
// first.
func (r *Repo) ListTeamInvitations(ctx context.Context, teamID int64, now time.Time) ([]teammodel.TeamInvitation, error) {
	rows := []teammodel.TeamInvitation{}
	err := r.conn(ctx).Where("team_id = ? AND expires_at > ? AND "+PendingInvitation, teamID, now).
		Order("created_at DESC, id DESC").Find(&rows).Error
	return rows, err
}

// ListInvitationsForEmail returns the invitations to the lowercase address
// still open at now, newest first.
func (r *Repo) ListInvitationsForEmail(ctx context.Context, email string, now time.Time) ([]teammodel.TeamInvitation, error) {
	rows := []teammodel.TeamInvitation{}
	err := r.conn(ctx).Where("email = ? AND expires_at > ? AND "+PendingInvitation, email, now).
		Order("created_at DESC, id DESC").Find(&rows).Error
	return rows, err
}

func (r *Repo) GetTeamInvitation(ctx context.Context, id int64) (teammodel.TeamInvitation, error) {
	return first[teammodel.TeamInvitation](r.conn(ctx).Where("id = ?", id))
}

func (r *Repo) GetTeamInvitationByTokenHash(ctx context.Context, tokenHash string) (teammodel.TeamInvitation, error) {
	return first[teammodel.TeamInvitation](r.conn(ctx).Where("token_hash = ?", tokenHash))
}

// RevokeTeamInvitation revokes a pending invitation of the team, from
// version, as a member; addon.ErrNotFound when the team has no such pending
// invitation.
func (r *Repo) RevokeTeamInvitation(ctx context.Context, teamID, callerID, version, id int64, act teammodel.TeamManagementActivity) (int64, error) {
	var next int64
	err := r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, teamID, callerID, version, act.CreatedAt); err != nil {
			return err
		}
		inv, err := first[teammodel.TeamInvitation](tx.Where("id = ? AND team_id = ? AND "+PendingInvitation, id, teamID))
		if err != nil {
			return err
		}
		if err := tx.Model(&teammodel.TeamInvitation{}).Where("id = ?", id).Update("revoked_at", act.CreatedAt).Error; err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action, act.TargetEmail = teamID, callerID, teammodel.TeamActivityInvitationRevoked, &inv.Email
		return Record(tx, act)
	})
	return next, err
}

// pendingOf is the team's invitation, read under the team's lock;
// ErrInvitationNotPending when it was accepted or revoked.
func pendingOf(tx *gorm.DB, teamID, id int64) (teammodel.TeamInvitation, error) {
	inv, err := first[teammodel.TeamInvitation](tx.Where("id = ? AND team_id = ?", id, teamID))
	if err != nil {
		return inv, err
	}
	if inv.AcceptedAt != nil || inv.RevokedAt != nil {
		return inv, ErrInvitationNotPending
	}
	return inv, nil
}

// DeclineTeamInvitation is the invitee declining: the invitation is revoked,
// and recorded with them as its actor. addon.ErrNotFound when the team is gone or
// the invitation is not of it; ErrInvitationNotPending when it was accepted
// or revoked meanwhile.
func (r *Repo) DeclineTeamInvitation(ctx context.Context, teamID, id int64, act teammodel.TeamManagementActivity) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := bumpTeam(tx, teamID, act.CreatedAt); err != nil {
			return err
		}
		// An expired invitation may still be declined: it only tidies up.
		inv, err := pendingOf(tx, teamID, id)
		if err != nil {
			return err
		}
		if err := tx.Model(&teammodel.TeamInvitation{}).Where("id = ?", id).Update("revoked_at", act.CreatedAt).Error; err != nil {
			return err
		}
		act.TeamID, act.Action, act.TargetEmail = teamID, teammodel.TeamActivityInvitationDeclined, &inv.Email
		return Record(tx, act)
	})
}

// AcceptTeamInvitation marks the invitation accepted by the member's account
// and adds them to the member's team, unless already in it. The team is
// locked first: addon.ErrNotFound when it is gone, or the invitation is not of it.
// ErrInvitationNotPending when the invitation was accepted, revoked or
// expired at now, by another accept meanwhile too, or its inviter is no
// longer in the team. ErrTeamCapReached when the member, not yet in the
// team, is already in maxTeams teams (0 is no cap).
func (r *Repo) AcceptTeamInvitation(ctx context.Context, id int64, m teammodel.TeamMember, now time.Time, maxTeams int64, act teammodel.TeamManagementActivity) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if err := bumpTeam(tx, m.TeamID, now); err != nil {
			return err
		}
		inv, err := pendingOf(tx, m.TeamID, id)
		if err != nil {
			return err
		}
		if !now.Before(inv.ExpiresAt) {
			return ErrInvitationNotPending
		}
		switch _, err := Member(tx, inv.TeamID, inv.InvitedBy); {
		case errors.Is(err, addon.ErrNotFound):
			return ErrInvitationNotPending
		case err != nil:
			return err
		}
		if maxTeams > 0 {
			switch _, err := Member(tx, m.TeamID, m.UserID); {
			case errors.Is(err, addon.ErrNotFound):
				if err := r.roomForTeam(tx, m.UserID, maxTeams); err != nil {
					return err
				}
			case err != nil:
				return err
			}
		}
		err = tx.Model(&teammodel.TeamInvitation{}).Where("id = ?", id).
			Updates(map[string]any{"accepted_at": now, "accepted_by": m.UserID}).Error
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&m).Error; err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action, act.TargetEmail = m.TeamID, m.UserID, teammodel.TeamActivityInvitationAccepted, &inv.Email
		return Record(tx, act)
	})
}

// MarkExpiredTeamInvitations marks up to limit invitations that expired by
// now and were neither accepted nor revoked before expiring, and not yet
// counted, as counted at now, and returns those it marked. Each is marked by
// its own conditional UPDATE, so an instance sweeping at the same time never
// marks one this one did. Revoked after expiring still counts: re-inviting
// an address revokes its expired invitation, and declining may follow expiry.
func (r *Repo) MarkExpiredTeamInvitations(ctx context.Context, now time.Time, limit int) ([]teammodel.TeamInvitation, error) {
	const unmarkedExpired = "expiry_counted_at IS NULL AND expires_at <= ? AND accepted_at IS NULL AND (revoked_at IS NULL OR revoked_at >= expires_at)"
	var rows []teammodel.TeamInvitation
	err := r.conn(ctx).Where(unmarkedExpired, now).Order("expires_at, id").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	marked := make([]teammodel.TeamInvitation, 0, len(rows))
	for _, inv := range rows {
		res := r.conn(ctx).Model(&teammodel.TeamInvitation{}).Where("id = ? AND "+unmarkedExpired, inv.ID, now).
			Update("expiry_counted_at", now)
		if res.Error != nil {
			return marked, res.Error
		}
		if res.RowsAffected == 1 {
			marked = append(marked, inv)
		}
	}
	return marked, nil
}

// sharesWithTeams selects shares with their team's name.
func sharesWithTeams(tx *gorm.DB) *gorm.DB {
	return tx.Model(&teammodel.WorkspaceShare{}).
		Select("addon_teams_workspace_shares.id, addon_teams_workspace_shares.created_at, addon_teams_workspace_shares.updated_at, addon_teams_workspace_shares.team_id, " +
			"addon_teams_workspace_shares.workspace_id, addon_teams_workspace_shares.user_id, addon_teams_workspace_shares.hide_tasks, " +
			"addon_teams_workspace_shares.hide_memory, addon_teams_workspace_shares.team_workspace_id, addon_teams_workspace_shares.manual_team_skills, " +
			"addon_teams_workspace_shares.own_mission, addon_teams_workspace_shares.own_self_learning_note, addon_teams_teams.name AS team_name").
		Joins("JOIN addon_teams_teams ON addon_teams_teams.id = addon_teams_workspace_shares.team_id")
}

// teamWorkspaceFor is the id of the team's team workspace of tw's name, which
// it creates from tw, recording that, when the team has none. Run it under
// the team's lock: the unique (team, name key) index would refuse a second
// one, but the lock keeps two shares from racing to it.
func teamWorkspaceFor(tx *gorm.DB, tw teammodel.TeamWorkspace, act teammodel.TeamManagementActivity) (int64, error) {
	got, err := first[teammodel.TeamWorkspace](tx.Where("team_id = ? AND name_key = ?", tw.TeamID, tw.NameKey))
	if err == nil {
		return got.ID, nil
	}
	if !errors.Is(err, addon.ErrNotFound) {
		return 0, err
	}
	if err := tx.Create(&tw).Error; err != nil {
		return 0, err
	}
	// The team workspace's id is fresh from the same generator as every
	// activity's, so it names this activity without colliding.
	act.ID, act.Action, act.TargetWorkspaceID = tw.ID, teammodel.TeamActivityTeamWorkspaceCreated, nil
	act.Details = TeamActivityDetails(map[string]string{"name": tw.Name})
	return tw.ID, Record(tx, act)
}

// SetWorkspaceShare shares a workspace with a team from version, and returns
// the share and the new version. The sharer's membership is read under the
// team's lock, so a removal committed meanwhile is seen and no share
// outlives it: addon.ErrNotFound when the team is gone or the sharer is not in it.
// A new share goes into the team workspace of tw's name, created from tw
// when the team has none. Sharing a workspace already shared sets what it
// holds back from the team, its auto opt-in to team skills and whether it
// keeps its own mission and self-learning note, recorded only
// when that changed; it stays in its team workspace. Turning auto opt-in off
// opts the workspace into the team skills it uses now, with ids from ids, so
// its agent loses none; only later ones start off.
func (r *Repo) SetWorkspaceShare(ctx context.Context, s teammodel.WorkspaceShare, tw teammodel.TeamWorkspace, ids func() int64, version int64, act teammodel.TeamManagementActivity) (WorkspaceShareWithTeam, int64, error) {
	var out WorkspaceShareWithTeam
	var next int64
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, s.TeamID, s.UserID, version, s.CreatedAt); err != nil {
			return err
		}
		act.TeamID, act.ActorUserID = s.TeamID, s.UserID
		old, err := first[teammodel.WorkspaceShare](tx.Where("team_id = ? AND workspace_id = ?", s.TeamID, s.WorkspaceID))
		if err != nil && !errors.Is(err, addon.ErrNotFound) {
			return err
		}
		isNew := errors.Is(err, addon.ErrNotFound)
		if !isNew && s.KeepMission {
			s.OwnMission = old.OwnMission
		}
		if !isNew && s.KeepSelfLearningNote {
			s.OwnSelfLearningNote = old.OwnSelfLearningNote
		}
		if err := oneTeamText(tx, &s, old, isNew); err != nil {
			return err
		}
		act.Details = TextDetails(act.Details, s)
		switch {
		case isNew:
			// Only a text the share uses seeds a team workspace it creates.
			tw.TeamID = s.TeamID
			if s.OwnMission {
				tw.Mission = ""
			}
			if s.OwnSelfLearningNote {
				tw.SelfLearningLoopNote = ""
			}
			if s.TeamWorkspaceID, err = teamWorkspaceFor(tx, tw, act); err != nil {
				return err
			}
		case s.ManualTeamSkills && !old.ManualTeamSkills:
			// Auto opt-in turned off: what its agent uses now stays on.
			if err := optInTeamSkillsOnNow(tx, old, ids, s.UpdatedAt); err != nil {
				return err
			}
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&s)
		if res.Error != nil {
			return res.Error
		}
		act.Action, act.TargetWorkspaceID = teammodel.TeamActivityWorkspaceShared, &s.WorkspaceID
		if res.RowsAffected == 0 {
			act.Action = teammodel.TeamActivityShareChanged
			res = tx.Model(&teammodel.WorkspaceShare{}).
				Where("team_id = ? AND workspace_id = ? AND user_id = ?", s.TeamID, s.WorkspaceID, s.UserID).
				Where("hide_tasks <> ? OR hide_memory <> ? OR manual_team_skills <> ? OR own_mission <> ? OR own_self_learning_note <> ?",
					s.HideTasks, s.HideMemory, s.ManualTeamSkills, s.OwnMission, s.OwnSelfLearningNote).
				Updates(map[string]any{
					"hide_tasks": s.HideTasks, "hide_memory": s.HideMemory, "manual_team_skills": s.ManualTeamSkills,
					"own_mission": s.OwnMission, "own_self_learning_note": s.OwnSelfLearningNote, "updated_at": s.UpdatedAt,
				})
			if res.Error != nil {
				return res.Error
			}
		}
		if !isNew && !old.HideTasks && s.HideTasks {
			// Its tasks held back now, the team can no longer follow its work.
			if err := r.deps.WorkspaceUnshared(tx, s.TeamID, s.WorkspaceID, s.UserID, s.UpdatedAt); err != nil {
				return err
			}
		}
		if res.RowsAffected > 0 {
			if err := Record(tx, act); err != nil {
				return err
			}
		}
		out, err = first[WorkspaceShareWithTeam](sharesWithTeams(tx).Where("addon_teams_workspace_shares.team_id = ? AND addon_teams_workspace_shares.workspace_id = ?", s.TeamID, s.WorkspaceID))
		return err
	})
	return out, next, err
}

// textDetails is a share's activity details with its team texts as the
// share has them, which the one-team rule or a part left out may have
// changed from what was asked. Details naming none are left as they are.
func TextDetails(details string, s teammodel.WorkspaceShare) string {
	v := map[string]string{}
	if json.Unmarshal([]byte(details), &v) != nil || v["teamMission"] == "" {
		return details
	}
	v["teamMission"], v["teamSelfLearningNote"] = onOff(!s.OwnMission), onOff(!s.OwnSelfLearningNote)
	return TeamActivityDetails(v)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// TeamTextInUse refuses a share using its team workspace's mission, or
// self-learning note (Note), while another team's share of the workspace
// already does.
type TeamTextInUse struct {
	TeamName string
	Note     bool
}

func (e *TeamTextInUse) Error() string {
	if e.Note {
		return "the workspace already uses the self-learning note of " + e.TeamName
	}
	return "the workspace already uses the mission of " + e.TeamName
}

// oneTeamText keeps a workspace on the mission, and the self-learning note,
// of one team at most. When s would start using one (a new share, or one
// keeping its own until now) while another team's share of the workspace
// uses it, a new share keeps its own instead and a change is refused. The
// workspace's row is held until the transaction ends, so two teams' shares
// cannot both pass.
func oneTeamText(tx *gorm.DB, s *teammodel.WorkspaceShare, old teammodel.WorkspaceShare, isNew bool) error {
	mission := !s.OwnMission && (isNew || old.OwnMission)
	note := !s.OwnSelfLearningNote && (isNew || old.OwnSelfLearningNote)
	if !mission && !note {
		return nil
	}
	if err := tx.Exec("UPDATE workspaces SET id = id WHERE id = ?", s.WorkspaceID).Error; err != nil {
		return err
	}
	others := []WorkspaceShareWithTeam{}
	if err := sharesWithTeams(tx).Where("addon_teams_workspace_shares.workspace_id = ? AND addon_teams_workspace_shares.team_id <> ?", s.WorkspaceID, s.TeamID).
		Order("addon_teams_teams.name ASC").Scan(&others).Error; err != nil {
		return err
	}
	for _, o := range others {
		switch {
		case mission && !o.OwnMission && isNew:
			s.OwnMission = true
		case mission && !o.OwnMission:
			return &TeamTextInUse{TeamName: o.TeamName}
		}
		switch {
		case note && !o.OwnSelfLearningNote && isNew:
			s.OwnSelfLearningNote = true
		case note && !o.OwnSelfLearningNote:
			return &TeamTextInUse{TeamName: o.TeamName, Note: true}
		}
	}
	return nil
}

// ListWorkspaceShares returns the owner's shares of a workspace, by team name.
func (r *Repo) ListWorkspaceShares(ctx context.Context, workspaceID, userID int64) ([]WorkspaceShareWithTeam, error) {
	rows := []WorkspaceShareWithTeam{}
	err := sharesWithTeams(r.conn(ctx)).
		Where("addon_teams_workspace_shares.workspace_id = ? AND addon_teams_workspace_shares.user_id = ?", workspaceID, userID).
		Order("addon_teams_teams.name ASC, addon_teams_teams.id ASC").
		Scan(&rows).Error
	return rows, err
}

// WorkspaceTeamName is a team a workspace is shared with.
type WorkspaceTeamName struct {
	WorkspaceID int64
	TeamID      int64
	TeamName    string
}

// ListWorkspaceTeamNames lists the teams each of the user's workspaces is
// shared with, a fork's being its parent's, by team name.
func (r *Repo) ListWorkspaceTeamNames(ctx context.Context, userID int64) ([]WorkspaceTeamName, error) {
	rows := []WorkspaceTeamName{}
	err := r.conn(ctx).Model(&workspaceRow{}).
		Distinct("workspaces.id AS workspace_id, addon_teams_teams.id AS team_id, addon_teams_teams.name AS team_name").
		Joins(SharedWorkspace).
		Joins("JOIN addon_teams_teams ON addon_teams_teams.id = addon_teams_workspace_shares.team_id").
		Where("workspaces.user_id = ? AND workspaces.archived_at IS NULL", userID).
		Order("team_name ASC, team_id ASC").
		Scan(&rows).Error
	return rows, err
}

// DeleteWorkspaceShare unshares the owner's workspace from a team, from
// version, and returns the new version; addon.ErrNotFound when the owner is not
// in the team or it was not shared there.
func (r *Repo) DeleteWorkspaceShare(ctx context.Context, workspaceID, teamID, userID, version int64, act teammodel.TeamManagementActivity, keep func(tx *gorm.DB, at time.Time) error) (int64, error) {
	var next int64
	err := r.change(ctx, func(tx *gorm.DB) error {
		var err error
		if next, err = ChangeTeam(tx, teamID, userID, version, act.CreatedAt); err != nil {
			return err
		}
		if err := keep(tx, act.CreatedAt); err != nil {
			return err
		}
		res := tx.Where("workspace_id = ? AND team_id = ? AND user_id = ?", workspaceID, teamID, userID).Delete(&teammodel.WorkspaceShare{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return addon.ErrNotFound
		}
		if err := dropTeamSkillChoices(tx, teamID, []int64{workspaceID}); err != nil {
			return err
		}
		if err := r.deps.WorkspaceUnshared(tx, teamID, workspaceID, userID, act.CreatedAt); err != nil {
			return err
		}
		act.TeamID, act.ActorUserID, act.Action, act.TargetWorkspaceID = teamID, userID, teammodel.TeamActivityWorkspaceUnshared, &workspaceID
		return Record(tx, act)
	})
	return next, err
}

// ListTeamActivities returns up to limit of the team's activities, newest
// first; with before, those older than that activity of the team, and none
// when the team has no such activity.
func (r *Repo) ListTeamActivities(ctx context.Context, teamID int64, limit int, before int64) ([]TeamActivityRow, error) {
	rows := []TeamActivityRow{}
	q := r.conn(ctx).Model(&teammodel.TeamManagementActivity{}).
		Select("addon_teams_management_activities.*, "+
			"COALESCE(actors.name, '') AS actor_name, COALESCE(actors.picture, '') AS actor_picture, "+
			"COALESCE(targets.name, '') AS target_name, COALESCE(targets.picture, '') AS target_picture").
		Joins("LEFT JOIN users AS actors ON actors.id = addon_teams_management_activities.actor_user_id").
		Joins("LEFT JOIN users AS targets ON targets.id = addon_teams_management_activities.target_user_id").
		Where("addon_teams_management_activities.team_id = ?", teamID)
	if before != 0 {
		b, err := first[teammodel.TeamManagementActivity](r.conn(ctx).Where("id = ? AND team_id = ?", before, teamID))
		if errors.Is(err, addon.ErrNotFound) {
			// No such activity of the team: nothing is older than it.
			return rows, nil
		}
		if err != nil {
			return nil, err
		}
		q = q.Where("(addon_teams_management_activities.created_at < ? OR (addon_teams_management_activities.created_at = ? AND addon_teams_management_activities.id < ?))",
			b.CreatedAt, b.CreatedAt, b.ID)
	}
	err := q.Order("addon_teams_management_activities.created_at DESC, addon_teams_management_activities.id DESC").Limit(limit).Scan(&rows).Error
	return rows, err
}

// sharedWorkspace joins a workspace to its shares with teams: its own, or
// its parent's for a fork, and only while the shared workspace is not
// archived. A team's reads add workspace_shares.team_id = ?.
const SharedWorkspace = "JOIN addon_teams_workspace_shares ON " +
	"(addon_teams_workspace_shares.workspace_id = workspaces.id OR addon_teams_workspace_shares.workspace_id = workspaces.fork_of_id) " +
	"JOIN workspaces AS shared ON shared.id = addon_teams_workspace_shares.workspace_id AND shared.archived_at IS NULL"

// CanReadWorkspaceInTeam reports whether the user is in the team and the
// workspace, not archived, is shared with it, itself or as a fork of a
// shared workspace.
func (r *Repo) CanReadWorkspaceInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return r.canReadInTeam(ctx, userID, teamID, workspaceID, false)
}

// CanReadTasksInTeam is CanReadWorkspaceInTeam for a share that does not
// hold its tasks back from the team.
func (r *Repo) CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error) {
	return r.canReadInTeam(ctx, userID, teamID, workspaceID, true)
}

func (r *Repo) canReadInTeam(ctx context.Context, userID, teamID, workspaceID int64, tasks bool) (bool, error) {
	var n int64
	q := r.conn(ctx).Model(&workspaceRow{}).
		Joins(SharedWorkspace).
		Where("addon_teams_workspace_shares.team_id = ?", teamID).
		Joins("JOIN addon_teams_members ON addon_teams_members.team_id = addon_teams_workspace_shares.team_id AND addon_teams_members.user_id = ?", userID).
		Where("workspaces.id = ? AND workspaces.archived_at IS NULL", workspaceID)
	if tasks {
		q = q.Where("addon_teams_workspace_shares.hide_tasks = ?", false)
	}
	err := q.Count(&n).Error
	return n > 0, err
}

// ListTeamWorkspaces returns the workspaces a team's members may read, by
// their team workspace's name, then name: those shared with it and their
// forks, none archived.
func (r *Repo) ListTeamWorkspaces(ctx context.Context, teamID int64) ([]TeamWorkspaceRow, error) {
	rows := []TeamWorkspaceRow{}
	err := r.conn(ctx).Model(&workspaceRow{}).
		Select("workspaces.id, workspaces.name, workspaces.fork_of_id, workspaces.user_id, "+
			"addon_teams_workspace_shares.team_workspace_id, addon_teams_workspaces.name AS shared_name, "+
			"users.name AS owner_name, users.picture AS owner_picture, addon_teams_workspace_shares.hide_tasks").
		Joins(SharedWorkspace).
		Where("addon_teams_workspace_shares.team_id = ?", teamID).
		Joins("JOIN addon_teams_workspaces ON addon_teams_workspaces.id = addon_teams_workspace_shares.team_workspace_id").
		Joins("LEFT JOIN users ON users.id = workspaces.user_id").
		Where("workspaces.archived_at IS NULL").
		Order("addon_teams_workspaces.name_key ASC, workspaces.name ASC, workspaces.id ASC").
		Scan(&rows).Error
	return rows, err
}

// MemberTeamWorkspace is a team workspace of the team, read while the user
// is in it; addon.ErrNotFound when not.
func MemberTeamWorkspace(tx *gorm.DB, userID, teamID, teamWorkspaceID int64) (teammodel.TeamWorkspace, error) {
	return first[teammodel.TeamWorkspace](tx.Model(&teammodel.TeamWorkspace{}).
		Joins("JOIN addon_teams_members AS m ON m.team_id = addon_teams_workspaces.team_id AND m.user_id = ?", userID).
		Where("addon_teams_workspaces.id = ? AND addon_teams_workspaces.team_id = ?", teamWorkspaceID, teamID))
}

// InvitedSeats counts the addresses other than email, none of them an
// account's, that an open invitation holds a seat for at now.
func (r *Repo) InvitedSeats(ctx context.Context, email string, now time.Time) (int64, error) {
	var invited int64
	err := r.conn(ctx).Model(&teammodel.TeamInvitation{}).
		Where("expires_at > ? AND email <> ? AND "+PendingInvitation+" AND email NOT IN (SELECT LOWER(email) FROM users WHERE email IS NOT NULL)", now, email).
		Distinct("email").Count(&invited).Error
	return invited, err
}

// OwnPanoDoc is the user's own Pano doc, while it has not expired by now;
// addon.ErrNotFound when not.
func (r *Repo) OwnPanoDoc(ctx context.Context, userID, docID int64, now time.Time) (PanoDoc, error) {
	return first[PanoDoc](r.conn(ctx).Where("id = ? AND user_id = ? AND expires_at > ?", docID, userID, now))
}

// Task is a server task, as a teammate's clone copies it.
type Task struct {
	ID          int64
	WorkspaceID int64
	Title       string
	Body        string
	// Attachments are the task's own files, as the server stores them: a
	// JSON list of objects with id, filename and mimeType. Bytes rather
	// than json.RawMessage, which a database driver cannot scan into.
	Attachments []byte
}

func (Task) TableName() string { return "tasks" }

// GetTask is a task, whoever owns it; addon.ErrNotFound when there is none.
func (r *Repo) GetTask(ctx context.Context, id int64) (Task, error) {
	return first[Task](r.conn(ctx).Select("id, workspace_id, title, body, attachments").Where("id = ?", id))
}

// Workspace is a server workspace, as team code checks and copies it.
type Workspace struct {
	ID         int64
	UserID     int64
	Name       string
	ForkOfID   int64
	ArchivedAt *time.Time
	// Description is the workspace's mission.
	Description          string
	SelfLearningLoopNote string
}

func (Workspace) TableName() string { return "workspaces" }

// OwnWorkspace is the user's own workspace; addon.ErrNotFound when there is
// none, or it is someone else's.
func (r *Repo) OwnWorkspace(ctx context.Context, id, userID int64) (Workspace, error) {
	return first[Workspace](r.conn(ctx).Where("id = ? AND user_id = ?", id, userID))
}

// ErrSkillsChanged is a copy of the team skills a person is losing that no
// longer matches them, or their own skills' names: plan it again.
const ErrSkillsChanged err = "the team skills to keep changed"

// SkillsLeaving names the shares about to end: every one of a team's, with
// UserID one member's, with WorkspaceID one workspace's.
type SkillsLeaving struct {
	TeamID      int64
	UserID      int64
	WorkspaceID int64
}
