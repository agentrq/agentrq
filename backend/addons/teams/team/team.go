// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package team runs teams, their members, invitations and workspace shares,
// and records each change. The rules:
//
//   - A team is seen only by its members. To anyone else it does not exist:
//     addon.ErrNotFound, as for an id nobody has.
//   - Every member is equal: any member renames the team, invites, revokes
//     an invitation, removes a member and deletes the team. Who may do what
//     is left to a system outside AgentRQ. The last member to leave deletes
//     the team.
//   - Every change names the team version it was made from, and is refused
//     with teamentity.TeamVersionError when another change landed first. An
//     invitee accepting or declining names none: they never loaded the team.
//   - Leaving or being removed unshares that member's workspaces from the
//     team.
//   - An invitation is accepted only by an account whose email is the invited
//     address, ignoring case, once, within 7 days, while its inviter is still
//     in the team. A team creates at most MaxInvitesPerDay invitations in any
//     24 hours, and an account at most MaxInvitesPerUserPerDay across all its
//     teams.
//   - An account is in at most MaxTeamsPerUser teams: past it, creating a
//     team or accepting an invitation is refused.
//   - Only a workspace's owner shares it, and only with a team they are in.
//     A fork is never shared on its own: it follows its parent.
package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
)

// maxName is the longest team name, in characters.
const maxName = 128

// Controller runs teams for the signed-in account, userID. A change returns
// the team's version after it.
type Controller interface {
	ListTeams(ctx context.Context, userID int64) ([]teamentity.Team, error)
	CreateTeam(ctx context.Context, userID int64, name string) (teamentity.Team, error)
	GetTeam(ctx context.Context, userID, teamID int64) (teamentity.Team, error)
	RenameTeam(ctx context.Context, ch teamentity.TeamChange, name string) (teamentity.Team, error)
	DeleteTeam(ctx context.Context, ch teamentity.TeamChange) error

	ListMembers(ctx context.Context, userID, teamID int64) (teamentity.TeamMembers, error)
	// RemoveMember removes a member; removing yourself is leaving.
	RemoveMember(ctx context.Context, ch teamentity.TeamChange, memberID int64) (int64, error)
	LeaveTeam(ctx context.Context, ch teamentity.TeamChange) error

	ListTeamInvitations(ctx context.Context, userID, teamID int64) (teamentity.TeamInvitations, error)
	CreateInvitation(ctx context.Context, ch teamentity.TeamChange, email string) (teamentity.CreateTeamInvitationResponse, error)
	RevokeInvitation(ctx context.Context, ch teamentity.TeamChange, invitationID int64) (int64, error)
	// ListMyInvitations is the invitations waiting for the account's email.
	ListMyInvitations(ctx context.Context, userID int64) ([]teamentity.TeamInvitation, error)
	PreviewInvitation(ctx context.Context, userID int64, token string) (teamentity.TeamInvitationPreview, error)
	// AcceptInvitation accepts by the link's token; AcceptInvitationByID from
	// the account's own list. Either way the email must be the account's.
	AcceptInvitation(ctx context.Context, userID int64, token string) (teamentity.Team, error)
	AcceptInvitationByID(ctx context.Context, userID, invitationID int64) (teamentity.Team, error)
	DeclineInvitation(ctx context.Context, userID, invitationID int64) error
	// CountExpiredInvitations records each invitation that expired since the
	// last sweep, once; it returns how many it counted.
	CountExpiredInvitations(ctx context.Context) (int, error)

	// ListActivities is a page of the team's changes, newest first.
	ListActivities(ctx context.Context, req teamentity.ListTeamActivitiesRequest) (teamentity.TeamActivities, error)

	ListShares(ctx context.Context, userID, workspaceID int64) ([]teamentity.WorkspaceShare, error)
	ShareWorkspace(ctx context.Context, ch teamentity.TeamChange, workspaceID int64, parts teamentity.SharedParts) (teamentity.WorkspaceShare, error)
	UnshareWorkspace(ctx context.Context, ch teamentity.TeamChange, workspaceID int64) (int64, error)
	// GetTeamWorkspaceTexts and SetTeamWorkspaceTexts are a team workspace's
	// mission and self-learning note, for a member of its team.
	GetTeamWorkspaceTexts(ctx context.Context, userID, teamID, teamWorkspaceID int64) (teamentity.TeamWorkspaceTexts, error)
	SetTeamWorkspaceTexts(ctx context.Context, ch teamentity.TeamChange, rq teamentity.SetTeamWorkspaceTexts) (teamentity.TeamWorkspaceTexts, error)
	// ListPanoShares, SharePanoDoc and UnsharePanoDoc are the account's own
	// Pano doc's shares, as for a workspace's.
	ListPanoShares(ctx context.Context, userID, docID int64) ([]teamentity.PanoDocShare, error)
	SharePanoDoc(ctx context.Context, ch teamentity.TeamChange, docID int64) (teamentity.PanoDocShare, error)
	UnsharePanoDoc(ctx context.Context, ch teamentity.TeamChange, docID int64) (int64, error)

	// CanReadTasksInTeam is the one check behind every read of a task in
	// the team: the account is in the team, and the workspace, or the parent
	// it is a fork of, is shared with it, its tasks not held back, and
	// neither is archived or deleted.
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	// ListTeamWorkspaces is the workspaces shared with the team, and their
	// forks, by shared name, each with the parts its share lets the team
	// read; addon.ErrNotFound unless the account is in it.
	ListTeamWorkspaces(ctx context.Context, userID, teamID int64) ([]teamentity.TeamWorkspace, error)
}

// Repository is what the controller reads and writes.
type Repository interface {
	InvitedSeats(ctx context.Context, email string, now time.Time) (int64, error)
	OwnWorkspace(ctx context.Context, id, userID int64) (teamrepo.Workspace, error)

	CreateTeam(ctx context.Context, team teammodel.Team, first teammodel.TeamMember, maxTeams int64, act teammodel.TeamManagementActivity) error
	GetTeam(ctx context.Context, id int64) (teammodel.Team, error)
	ListTeamsForUser(ctx context.Context, userID int64) ([]teamrepo.TeamWithCount, error)
	CountTeamMembers(ctx context.Context, teamID int64) (int64, error)
	RenameTeam(ctx context.Context, teamID, callerID, version int64, name string, act teammodel.TeamManagementActivity) (int64, error)
	DeleteTeam(ctx context.Context, teamID, callerID, version int64, act teammodel.TeamManagementActivity, keep Keep) ([]string, error)
	GetTeamMember(ctx context.Context, teamID, userID int64) (teammodel.TeamMember, error)
	ListTeamMembers(ctx context.Context, teamID int64) ([]teamrepo.TeamMemberWithUser, error)
	RemoveTeamMember(ctx context.Context, teamID, callerID, userID, version int64, act teammodel.TeamManagementActivity, deletedID int64, keep Keep) (int64, bool, []string, error)
	CreateTeamInvitation(ctx context.Context, inv teammodel.TeamInvitation, version int64, since time.Time, teamLimit, userLimit int64, act teammodel.TeamManagementActivity) (int64, error)
	ListTeamInvitations(ctx context.Context, teamID int64, now time.Time) ([]teammodel.TeamInvitation, error)
	ListInvitationsForEmail(ctx context.Context, email string, now time.Time) ([]teammodel.TeamInvitation, error)
	GetTeamInvitation(ctx context.Context, id int64) (teammodel.TeamInvitation, error)
	GetTeamInvitationByTokenHash(ctx context.Context, tokenHash string) (teammodel.TeamInvitation, error)
	RevokeTeamInvitation(ctx context.Context, teamID, callerID, version, id int64, act teammodel.TeamManagementActivity) (int64, error)
	DeclineTeamInvitation(ctx context.Context, teamID, id int64, act teammodel.TeamManagementActivity) error
	AcceptTeamInvitation(ctx context.Context, id int64, member teammodel.TeamMember, now time.Time, maxTeams int64, act teammodel.TeamManagementActivity) error
	MarkExpiredTeamInvitations(ctx context.Context, now time.Time, limit int) ([]teammodel.TeamInvitation, error)
	SetWorkspaceShare(ctx context.Context, s teammodel.WorkspaceShare, tw teammodel.TeamWorkspace, ids func() int64, version int64, act teammodel.TeamManagementActivity) (teamrepo.WorkspaceShareWithTeam, int64, error)
	ListWorkspaceShares(ctx context.Context, workspaceID, userID int64) ([]teamrepo.WorkspaceShareWithTeam, error)
	DeleteWorkspaceShare(ctx context.Context, workspaceID, teamID, userID, version int64, act teammodel.TeamManagementActivity, keep Keep) (int64, error)
	GetTeamWorkspace(ctx context.Context, userID, teamID, teamWorkspaceID int64) (teammodel.TeamWorkspace, error)
	SetTeamWorkspaceTexts(ctx context.Context, tw teammodel.TeamWorkspace, userID, version, fromWorkspaceID int64, act teammodel.TeamManagementActivity) (teammodel.TeamWorkspace, int64, error)
	OwnPanoDoc(ctx context.Context, userID, docID int64, now time.Time) (teamrepo.PanoDoc, error)
	SetPanoDocShare(ctx context.Context, s teammodel.PanoDocShare, version int64, act teammodel.TeamManagementActivity) (teamrepo.PanoDocShareWithTeam, int64, error)
	ListPanoDocShares(ctx context.Context, docID, userID int64) ([]teamrepo.PanoDocShareWithTeam, error)
	DeletePanoDocShare(ctx context.Context, docID, teamID, userID, version int64, act teammodel.TeamManagementActivity) (int64, error)
	ListTeamActivities(ctx context.Context, teamID int64, limit int, before int64) ([]teamrepo.TeamActivityRow, error)
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ListTeamWorkspaces(ctx context.Context, teamID int64) ([]teamrepo.TeamWorkspaceRow, error)
}

// Keep is the step of a change that ends shares which keeps the copies of
// the team skills their owners lose: it runs in the change's transaction, at
// the change's time.
type Keep = func(tx *gorm.DB, at time.Time) error

// SkillKeeper copies the team skills people are about to lose to their
// accounts: it writes the copies' files and plans the step that stores
// them, which is teamrepo.ErrSkillsChanged when the skills changed since.
type SkillKeeper interface {
	KeepTeamSkills(ctx context.Context, sel teamrepo.SkillsLeaving) (keep Keep, written []string, err error)
	// PurgeSkillBlobs deletes the copies' files KeepTeamSkills wrote, when
	// the change does not commit.
	PurgeSkillBlobs(storageIDs []string)
	// PurgeTeamSkillBlobs deletes the files of team skills the change
	// deleted, once it has committed.
	PurgeTeamSkillBlobs(storageIDs []string)
}

// IDs makes ids, as addon.Host's NextID does.
type IDs interface {
	NextID() int64
}

// Accounts are addon.Host's reads of accounts and seats, which team code
// reads them through, as an add-on would.
type Accounts interface {
	Users(ctx context.Context, ids []int64) (map[int64]addon.User, error)
	UserByEmail(ctx context.Context, email string) (addon.User, error)
	Seats(ctx context.Context) (addon.Seats, error)
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	IDGen      IDs
	// Count counts one of the team telemetry actions, as addon.Host's
	// Count does; nil counts nothing.
	Count func(ctx context.Context, c addon.Count)
	// Emit tells of a change as addon.Host's Emit does: workspace.shared.
	// nil tells of nothing.
	Emit func(ctx context.Context, e addon.Event) error
	// Skills keeps the team skills of whoever loses them.
	Skills SkillKeeper
	// Accounts reads accounts and the license's seats, as addon.Host does.
	Accounts Accounts
	// Mail sends invitations, as addon.Host's Mail does; nil when the server
	// sends none or invitations go by link, and the inviter is then given
	// the link to send.
	Mail func(ctx context.Context, to, subject, body string) error
	// BaseURL is the web app's, which invitation links start with.
	BaseURL string
	// MaxInvitesPerDay is how many invitations a team may create in any 24
	// hours; 0 turns invitations off.
	MaxInvitesPerDay int
	// MaxInvitesPerUserPerDay is how many invitations one account may create
	// in any 24 hours, across all its teams; 0 is no such cap.
	MaxInvitesPerUserPerDay int
	// MaxTeamsPerUser is how many teams one account may be in; 0 is no cap.
	MaxTeamsPerUser int
	// Now is the clock; nil is time.Now in UTC.
	Now func() time.Time
}

type controller struct {
	repo      Repository
	ids       IDs
	count     func(ctx context.Context, c addon.Count)
	emitEvent func(ctx context.Context, e addon.Event) error
	skills    SkillKeeper
	accounts  Accounts
	mail      func(ctx context.Context, to, subject, body string) error
	baseURL   string
	maxInvite int
	maxByUser int
	maxTeams  int
	now       func() time.Time
}

// New returns a teams controller.
func New(p Params) Controller {
	c := &controller{
		repo: p.Repository, ids: p.IDGen, count: p.Count, emitEvent: p.Emit, skills: p.Skills, accounts: p.Accounts, mail: p.Mail,
		baseURL: strings.TrimRight(p.BaseURL, "/"), maxInvite: p.MaxInvitesPerDay,
		maxByUser: p.MaxInvitesPerUserPerDay, maxTeams: p.MaxTeamsPerUser, now: p.Now,
	}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	return c
}

func teamErr(kind teamentity.TeamErrorKind, format string, a ...any) error {
	return &teamentity.TeamError{Kind: kind, Message: fmt.Sprintf(format, a...)}
}

// fromRepo turns a version conflict into the person's error, carrying the
// team's version now.
func fromRepo(err error) error {
	var vc *teamrepo.TeamVersionConflict
	if errors.As(err, &vc) {
		return &teamentity.TeamVersionError{Version: vc.Current}
	}
	var ti *teamrepo.TeamTextInUse
	if errors.As(err, &ti) {
		what := "mission"
		if ti.Note {
			what = "self-learning strategy"
		}
		return teamErr(teamentity.TeamInvalid, "this workspace already uses the team %s of %s: turn it off there first", what, ti.TeamName)
	}
	return err
}

// cleanName is a team name trimmed, 1 to maxName characters, on one line: a
// team's name goes into the invitation mail sent in its name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return "", teamErr(teamentity.TeamInvalid, "a team name is 1 to %d characters", maxName)
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", teamErr(teamentity.TeamInvalid, "a team name is one line of text")
	}
	return name, nil
}

// activity is a new activity row, made now; the repository fills in what
// the change was.
func (c *controller) activity() teammodel.TeamManagementActivity {
	return teammodel.TeamManagementActivity{ID: c.ids.NextID(), CreatedAt: c.now()}
}

// emit counts one of the team telemetry actions a person took.
func (c *controller) emit(ctx context.Context, action string, userID, workspaceID int64) {
	if c.count == nil {
		return
	}
	c.count(ctx, addon.Count{Action: action, UserID: userID, WorkspaceID: workspaceID, Actor: "human"})
}

func (c *controller) ListTeams(ctx context.Context, userID int64) ([]teamentity.Team, error) {
	rows, err := c.repo.ListTeamsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]teamentity.Team, len(rows))
	for i, t := range rows {
		out[i] = teamentity.Team{ID: t.ID, Name: t.Name, Version: t.Version, MemberCount: t.MemberCount, CreatedAt: t.CreatedAt}
	}
	return out, nil
}

func (c *controller) CreateTeam(ctx context.Context, userID int64, name string) (teamentity.Team, error) {
	name, err := cleanName(name)
	if err != nil {
		return teamentity.Team{}, err
	}
	now := c.now()
	team := teammodel.Team{ID: c.ids.NextID(), Name: name, CreatedAt: now, UpdatedAt: now}
	first := teammodel.TeamMember{ID: c.ids.NextID(), TeamID: team.ID, UserID: userID, CreatedAt: now, UpdatedAt: now}
	act := c.activity()
	act.ActorUserID = userID
	if err := c.repo.CreateTeam(ctx, team, first, int64(c.maxTeams), act); err != nil {
		return teamentity.Team{}, c.teamCap(err)
	}
	c.emit(ctx, teamentity.CountTeamCreate, userID, 0)
	return teamentity.Team{ID: team.ID, Name: name, Version: 1, MemberCount: 1, CreatedAt: now}, nil
}

// teamCap turns the repository's teamrepo.ErrTeamCapReached into the person's
// error, and returns any other as it is.
func (c *controller) teamCap(err error) error {
	if errors.Is(err, teamrepo.ErrTeamCapReached) {
		return &teamentity.TeamError{
			Kind: teamentity.TeamForbidden, Reason: teamentity.TeamLimitReason,
			Message: fmt.Sprintf("you are in the most teams this server allows (%d): leave one first", c.maxTeams),
		}
	}
	return err
}

// member is addon.ErrNotFound unless the account is in the team.
func (c *controller) member(ctx context.Context, userID, teamID int64) error {
	_, err := c.repo.GetTeamMember(ctx, teamID, userID)
	return err
}

// team is the team as its members see it.
func (c *controller) team(ctx context.Context, teamID int64) (teamentity.Team, error) {
	t, err := c.repo.GetTeam(ctx, teamID)
	if err != nil {
		return teamentity.Team{}, err
	}
	n, err := c.repo.CountTeamMembers(ctx, teamID)
	if err != nil {
		return teamentity.Team{}, err
	}
	return teamentity.Team{ID: t.ID, Name: t.Name, Version: t.Version, MemberCount: n, CreatedAt: t.CreatedAt}, nil
}

func (c *controller) GetTeam(ctx context.Context, userID, teamID int64) (teamentity.Team, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return teamentity.Team{}, err
	}
	return c.team(ctx, teamID)
}

// version is the team's version now; addon.ErrNotFound when it is gone.
func (c *controller) version(ctx context.Context, teamID int64) (int64, error) {
	t, err := c.repo.GetTeam(ctx, teamID)
	return t.Version, err
}

// RenameTeam answers the team at the version the rename made, which a
// change landing right after must not move.
func (c *controller) RenameTeam(ctx context.Context, ch teamentity.TeamChange, name string) (teamentity.Team, error) {
	name, err := cleanName(name)
	if err != nil {
		return teamentity.Team{}, err
	}
	next, err := c.repo.RenameTeam(ctx, ch.TeamID, ch.UserID, ch.Version, name, c.activity())
	if err != nil {
		return teamentity.Team{}, fromRepo(err)
	}
	audit.SuccessFromContext(ctx, teamentity.AuditTeamRename).Str("team_id", monoflake.ID(ch.TeamID).String()).Msg("team renamed")
	t, err := c.team(ctx, ch.TeamID)
	if err != nil {
		return teamentity.Team{}, err
	}
	t.Name, t.Version = name, next
	return t, nil
}

func (c *controller) DeleteTeam(ctx context.Context, ch teamentity.TeamChange) error {
	return c.keeping(ctx, teamrepo.SkillsLeaving{TeamID: ch.TeamID}, func(keep Keep) ([]string, error) {
		return c.repo.DeleteTeam(ctx, ch.TeamID, ch.UserID, ch.Version, c.activity(), keep)
	})
}

// keepTries is how many times a change that ends shares plans the team
// skills their owners keep, when the skills change under it.
const keepTries = 3

// keeping makes a change that ends the shares sel names, with the copies of
// the team skills their owners keep, and purges the blobs it returns once it
// has committed. The copies are planned and written first, and dropped if
// the change fails; planned again if the skills changed meanwhile.
func (c *controller) keeping(ctx context.Context, sel teamrepo.SkillsLeaving, change func(Keep) ([]string, error)) error {
	for try := 1; ; try++ {
		keep, written, err := c.skills.KeepTeamSkills(ctx, sel)
		if err != nil {
			return err
		}
		purge, err := change(keep)
		if err != nil {
			c.skills.PurgeSkillBlobs(written)
			if errors.Is(err, teamrepo.ErrSkillsChanged) {
				if try < keepTries {
					continue
				}
				return teamErr(teamentity.TeamConflict, "the team's skills kept changing while their copies were made: try again")
			}
			return fromRepo(err)
		}
		c.skills.PurgeTeamSkillBlobs(purge)
		return nil
	}
}

func (c *controller) ListMembers(ctx context.Context, userID, teamID int64) (teamentity.TeamMembers, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return teamentity.TeamMembers{}, err
	}
	rows, err := c.repo.ListTeamMembers(ctx, teamID)
	if err != nil {
		return teamentity.TeamMembers{}, err
	}
	v, err := c.version(ctx, teamID)
	if err != nil {
		return teamentity.TeamMembers{}, err
	}
	out := teamentity.TeamMembers{Members: make([]teamentity.TeamMember, len(rows)), Version: v}
	for i, m := range rows {
		out.Members[i] = teamentity.TeamMember{UserID: m.UserID, Name: m.Name, Email: m.Email, Picture: m.Picture, JoinedAt: m.CreatedAt}
	}
	return out, nil
}

// RemoveMember leaves the membership checks to the repository, which reads
// them under the team's lock.
func (c *controller) RemoveMember(ctx context.Context, ch teamentity.TeamChange, memberID int64) (int64, error) {
	var next int64
	err := c.keeping(ctx, teamrepo.SkillsLeaving{TeamID: ch.TeamID, UserID: memberID}, func(keep Keep) ([]string, error) {
		n, _, purge, err := c.repo.RemoveTeamMember(ctx, ch.TeamID, ch.UserID, memberID, ch.Version, c.activity(), c.ids.NextID(), keep)
		next = n
		return purge, err
	})
	return next, err
}

func (c *controller) LeaveTeam(ctx context.Context, ch teamentity.TeamChange) error {
	_, err := c.RemoveMember(ctx, ch, ch.UserID)
	return err
}

// maxActivities is the most activities one page holds; defaultActivities a
// page that names no limit.
const (
	maxActivities     = 100
	defaultActivities = 20
)

func (c *controller) ListActivities(ctx context.Context, req teamentity.ListTeamActivitiesRequest) (teamentity.TeamActivities, error) {
	if err := c.member(ctx, req.UserID, req.TeamID); err != nil {
		return teamentity.TeamActivities{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultActivities
	}
	rows, err := c.repo.ListTeamActivities(ctx, req.TeamID, min(limit, maxActivities), req.Before)
	if err != nil {
		return teamentity.TeamActivities{}, err
	}
	v, err := c.version(ctx, req.TeamID)
	if err != nil {
		return teamentity.TeamActivities{}, err
	}
	out := teamentity.TeamActivities{Activities: make([]teamentity.TeamActivity, len(rows)), Version: v}
	for i, r := range rows {
		a := teamentity.TeamActivity{
			ID: r.ID, Action: r.Action, CreatedAt: r.CreatedAt,
			Actor:   teamentity.TeamOwner{UserID: r.ActorUserID, Name: r.ActorName, Picture: r.ActorPicture},
			Details: map[string]string{},
		}
		if r.TargetUserID != nil {
			a.Target = teamentity.TeamOwner{UserID: *r.TargetUserID, Name: r.TargetName, Picture: r.TargetPicture}
		}
		if r.TargetEmail != nil {
			a.TargetEmail = *r.TargetEmail
		}
		if r.TargetWorkspaceID != nil {
			a.TargetWorkspaceID = *r.TargetWorkspaceID
		}
		// Written by this package only, as an object of strings.
		_ = json.Unmarshal([]byte(r.Details), &a.Details)
		out.Activities[i] = a
	}
	return out, nil
}
