// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package team runs teams, their members, invitations and workspace shares,
// and records each change. The rules:
//
//   - A team is seen only by its members. To anyone else it does not exist:
//     base.ErrNotFound, as for an id nobody has.
//   - Every member is equal: any member renames the team, invites, revokes
//     an invitation, removes a member and deletes the team. Who may do what
//     is left to a system outside AgentRQ. The last member to leave deletes
//     the team.
//   - Every change names the team version it was made from, and is refused
//     with entity.TeamVersionError when another change landed first. An
//     invitee accepting or declining names none: they never loaded the team.
//   - Leaving or being removed unshares that member's workspaces from the
//     team.
//   - An invitation is accepted only by an account whose email is the invited
//     address, ignoring case, once, within 7 days, while its inviter is still
//     in the team. A team creates at most MaxInvitesPerDay invitations in any
//     24 hours, and an account at most MaxInvitesPerUserPerDay across all its
//     teams.
//   - Only a workspace's owner shares it, and only with a team they are in.
//     A fork is never shared on its own: it follows its parent.
package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
)

// maxName is the longest team name, in characters.
const maxName = 128

// Controller runs teams for the signed-in account, userID. A change returns
// the team's version after it.
type Controller interface {
	ListTeams(ctx context.Context, userID int64) ([]entity.Team, error)
	CreateTeam(ctx context.Context, userID int64, name string) (entity.Team, error)
	GetTeam(ctx context.Context, userID, teamID int64) (entity.Team, error)
	RenameTeam(ctx context.Context, ch entity.TeamChange, name string) (entity.Team, error)
	// SetIssueKey sets the team's issue key, 3 capital letters, once.
	SetIssueKey(ctx context.Context, ch entity.TeamChange, key string) (entity.Team, error)
	DeleteTeam(ctx context.Context, ch entity.TeamChange) error

	ListMembers(ctx context.Context, userID, teamID int64) (entity.TeamMembers, error)
	// RemoveMember removes a member; removing yourself is leaving.
	RemoveMember(ctx context.Context, ch entity.TeamChange, memberID int64) (int64, error)
	LeaveTeam(ctx context.Context, ch entity.TeamChange) error

	ListTeamInvitations(ctx context.Context, userID, teamID int64) (entity.TeamInvitations, error)
	CreateInvitation(ctx context.Context, ch entity.TeamChange, email string) (entity.CreateTeamInvitationResponse, error)
	RevokeInvitation(ctx context.Context, ch entity.TeamChange, invitationID int64) (int64, error)
	// ListMyInvitations is the invitations waiting for the account's email.
	ListMyInvitations(ctx context.Context, userID int64) ([]entity.TeamInvitation, error)
	PreviewInvitation(ctx context.Context, userID int64, token string) (entity.TeamInvitationPreview, error)
	// AcceptInvitation accepts by the link's token; AcceptInvitationByID from
	// the account's own list. Either way the email must be the account's.
	AcceptInvitation(ctx context.Context, userID int64, token string) (entity.Team, error)
	AcceptInvitationByID(ctx context.Context, userID, invitationID int64) (entity.Team, error)
	DeclineInvitation(ctx context.Context, userID, invitationID int64) error
	// CountExpiredInvitations records each invitation that expired since the
	// last sweep, once; it returns how many it counted.
	CountExpiredInvitations(ctx context.Context) (int, error)

	// ListActivities is a page of the team's changes, newest first.
	ListActivities(ctx context.Context, req entity.ListTeamActivitiesRequest) (entity.TeamActivities, error)

	ListShares(ctx context.Context, userID, workspaceID int64) ([]entity.WorkspaceShare, error)
	ShareWorkspace(ctx context.Context, ch entity.TeamChange, workspaceID int64, parts entity.SharedParts) (entity.WorkspaceShare, error)
	UnshareWorkspace(ctx context.Context, ch entity.TeamChange, workspaceID int64) (int64, error)
	// GetTeamWorkspaceTexts and SetTeamWorkspaceTexts are a team workspace's
	// mission and self-learning note, for a member of its team.
	GetTeamWorkspaceTexts(ctx context.Context, userID, teamID, teamWorkspaceID int64) (entity.TeamWorkspaceTexts, error)
	SetTeamWorkspaceTexts(ctx context.Context, ch entity.TeamChange, rq entity.SetTeamWorkspaceTexts) (entity.TeamWorkspaceTexts, error)
	// ListPanoShares, SharePanoDoc and UnsharePanoDoc are the account's own
	// Pano doc's shares, as for a workspace's.
	ListPanoShares(ctx context.Context, userID, docID int64) ([]entity.PanoDocShare, error)
	SharePanoDoc(ctx context.Context, ch entity.TeamChange, docID int64) (entity.PanoDocShare, error)
	UnsharePanoDoc(ctx context.Context, ch entity.TeamChange, docID int64) (int64, error)

	// CanReadTasksInTeam is the one check behind every read of a task in
	// the team: the account is in the team, and the workspace, or the parent
	// it is a fork of, is shared with it, its tasks not held back, and
	// neither is archived or deleted.
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	// ListTeamWorkspaces is the workspaces shared with the team, and their
	// forks, by shared name, each with the parts its share lets the team
	// read; base.ErrNotFound unless the account is in it.
	ListTeamWorkspaces(ctx context.Context, userID, teamID int64) ([]entity.TeamWorkspace, error)
}

// Repository is what the controller reads and writes.
type Repository interface {
	SystemGetUser(ctx context.Context, id int64) (model.User, error)
	GetWorkspace(ctx context.Context, id int64, userID int64) (model.Workspace, error)

	CreateTeam(ctx context.Context, team model.Team, first model.TeamMember, act model.TeamManagementActivity) error
	GetTeam(ctx context.Context, id int64) (model.Team, error)
	ListTeamsForUser(ctx context.Context, userID int64) ([]base.TeamWithCount, error)
	CountTeamMembers(ctx context.Context, teamID int64) (int64, error)
	RenameTeam(ctx context.Context, teamID, callerID, version int64, name string, act model.TeamManagementActivity) (int64, error)
	SetTeamIssueKey(ctx context.Context, teamID, callerID, version int64, key string, act model.TeamManagementActivity) (int64, error)
	DeleteTeam(ctx context.Context, teamID, callerID, version int64, act model.TeamManagementActivity, keep base.TeamSkillCopies) ([]string, error)
	GetTeamMember(ctx context.Context, teamID, userID int64) (model.TeamMember, error)
	ListTeamMembers(ctx context.Context, teamID int64) ([]base.TeamMemberWithUser, error)
	RemoveTeamMember(ctx context.Context, teamID, callerID, userID, version int64, act model.TeamManagementActivity, deletedID int64, keep base.TeamSkillCopies) (int64, bool, []string, error)
	CreateTeamInvitation(ctx context.Context, inv model.TeamInvitation, version int64, since time.Time, teamLimit, userLimit int64, act model.TeamManagementActivity) (int64, error)
	ListTeamInvitations(ctx context.Context, teamID int64, now time.Time) ([]model.TeamInvitation, error)
	ListInvitationsForEmail(ctx context.Context, email string, now time.Time) ([]model.TeamInvitation, error)
	GetTeamInvitation(ctx context.Context, id int64) (model.TeamInvitation, error)
	GetTeamInvitationByTokenHash(ctx context.Context, tokenHash string) (model.TeamInvitation, error)
	RevokeTeamInvitation(ctx context.Context, teamID, callerID, version, id int64, act model.TeamManagementActivity) (int64, error)
	DeclineTeamInvitation(ctx context.Context, teamID, id int64, act model.TeamManagementActivity) error
	AcceptTeamInvitation(ctx context.Context, id int64, member model.TeamMember, now time.Time, act model.TeamManagementActivity) error
	MarkExpiredTeamInvitations(ctx context.Context, now time.Time, limit int) ([]model.TeamInvitation, error)
	SetWorkspaceShare(ctx context.Context, s model.WorkspaceShare, tw model.TeamWorkspace, ids func() int64, version int64, act model.TeamManagementActivity) (base.WorkspaceShareWithTeam, int64, error)
	ListWorkspaceShares(ctx context.Context, workspaceID, userID int64) ([]base.WorkspaceShareWithTeam, error)
	DeleteWorkspaceShare(ctx context.Context, workspaceID, teamID, userID, version int64, act model.TeamManagementActivity, keep base.TeamSkillCopies) (int64, error)
	GetTeamWorkspace(ctx context.Context, userID, teamID, teamWorkspaceID int64) (model.TeamWorkspace, error)
	SetTeamWorkspaceTexts(ctx context.Context, tw model.TeamWorkspace, userID, version, fromWorkspaceID int64, act model.TeamManagementActivity) (model.TeamWorkspace, int64, error)
	GetPanoDoc(ctx context.Context, userID, id int64, now time.Time) (model.PanoDoc, error)
	SetPanoDocShare(ctx context.Context, s model.PanoDocShare, version int64, act model.TeamManagementActivity) (base.PanoDocShareWithTeam, int64, error)
	ListPanoDocShares(ctx context.Context, docID, userID int64) ([]base.PanoDocShareWithTeam, error)
	DeletePanoDocShare(ctx context.Context, docID, teamID, userID, version int64, act model.TeamManagementActivity) (int64, error)
	ListTeamActivities(ctx context.Context, teamID int64, limit int, before int64) ([]base.TeamActivityRow, error)
	CanReadTasksInTeam(ctx context.Context, userID, teamID, workspaceID int64) (bool, error)
	ListTeamWorkspaces(ctx context.Context, teamID int64) ([]base.TeamWorkspaceRow, error)
}

// SkillKeeper copies the team skills people are about to lose to their
// accounts (crud.TeamSkillKeeper).
type SkillKeeper interface {
	KeepTeamSkills(ctx context.Context, sel base.TeamSkillsLeaving) (base.TeamSkillCopies, []string, error)
	PurgeSkillBlobs(storageIDs []string)
}

// Publisher carries telemetry.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	IDGen      idgen.Service
	PubSub     Publisher
	// Skills keeps the team skills of whoever loses them.
	Skills SkillKeeper
	// Mailer sends invitations; nil when no SMTP is configured, and the
	// inviter is then given the link to send.
	Mailer smtp.Service
	// BaseURL is the web app's, which invitation links start with.
	BaseURL string
	// MaxInvitesPerDay is how many invitations a team may create in any 24
	// hours; 0 turns invitations off.
	MaxInvitesPerDay int
	// MaxInvitesPerUserPerDay is how many invitations one account may create
	// in any 24 hours, across all its teams; 0 is no such cap.
	MaxInvitesPerUserPerDay int
	// ProjectsEnabled is whether teams may have projects
	// (teams.maxProjectsPerTeam above 0), which the team's answers say.
	ProjectsEnabled bool
	// Now is the clock; nil is time.Now in UTC.
	Now func() time.Time
}

type controller struct {
	repo      Repository
	ids       idgen.Service
	pubsub    Publisher
	skills    SkillKeeper
	mailer    smtp.Service
	baseURL   string
	maxInvite int
	maxByUser int
	projects  bool
	now       func() time.Time
}

// New returns a teams controller.
func New(p Params) Controller {
	c := &controller{
		repo: p.Repository, ids: p.IDGen, pubsub: p.PubSub, skills: p.Skills, mailer: p.Mailer,
		baseURL: strings.TrimRight(p.BaseURL, "/"), maxInvite: p.MaxInvitesPerDay,
		maxByUser: p.MaxInvitesPerUserPerDay, projects: p.ProjectsEnabled, now: p.Now,
	}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	return c
}

func teamErr(kind entity.TeamErrorKind, format string, a ...any) error {
	return &entity.TeamError{Kind: kind, Message: fmt.Sprintf(format, a...)}
}

// fromRepo turns a version conflict into the person's error, carrying the
// team's version now.
func fromRepo(err error) error {
	var vc *base.TeamVersionConflict
	if errors.As(err, &vc) {
		return &entity.TeamVersionError{Version: vc.Current, Of: vc.Of}
	}
	var ti *base.TeamTextInUse
	if errors.As(err, &ti) {
		what := "mission"
		if ti.Note {
			what = "self-learning strategy"
		}
		return teamErr(entity.TeamInvalid, "this workspace already uses the team %s of %s: turn it off there first", what, ti.TeamName)
	}
	return err
}

// cleanName is a team name trimmed, 1 to maxName characters, on one line: a
// team's name goes into the invitation mail sent in its name.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return "", teamErr(entity.TeamInvalid, "a team name is 1 to %d characters", maxName)
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", teamErr(entity.TeamInvalid, "a team name is one line of text")
	}
	return name, nil
}

// activity is a new activity row, made now; the repository fills in what
// the change was.
func (c *controller) activity() model.TeamManagementActivity {
	return model.TeamManagementActivity{ID: c.ids.NextID(), CreatedAt: c.now()}
}

func (c *controller) emit(ctx context.Context, action entity.Action, userID, workspaceID, resourceID int64) {
	if c.pubsub == nil {
		return
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, WorkspaceID: workspaceID, UserID: userID, ResourceType: entity.ResourceTeam,
		ResourceID: resourceID, Actor: entity.ActorHuman, Origin: entity.OriginAPI,
	}})
}

// emitIssues tells the team's members that a clean-up worked its issues out
// again: tasks unlinked, an assignee cleared. Not counted by telemetry.
func (c *controller) emitIssues(ctx context.Context, userID, teamID int64, issueIDs []int64) {
	if c.pubsub == nil {
		return
	}
	for _, id := range issueIDs {
		_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
			Action: entity.ActionIssueSync, UserID: userID, TeamID: teamID, ResourceType: entity.ResourceTeamIssue,
			ResourceID: id, Actor: entity.ActorHuman, Origin: entity.OriginAPI,
		}})
	}
}

// projectPartsDropped tells the team's open project pages to read again
// after a change that may have taken parts off its projects, which sends
// no project event of its own.
func (c *controller) projectPartsDropped(ctx context.Context, userID, teamID int64) {
	if c.pubsub == nil {
		return
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: entity.ActionProjectPartsDrop, UserID: userID, TeamID: teamID, ResourceType: entity.ResourceTeamProject,
		Actor: entity.ActorHuman, Origin: entity.OriginAPI,
	}})
}

func (c *controller) ListTeams(ctx context.Context, userID int64) ([]entity.Team, error) {
	rows, err := c.repo.ListTeamsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Team, len(rows))
	for i, t := range rows {
		out[i] = entity.Team{ID: t.ID, Name: t.Name, Version: t.Version, MemberCount: t.MemberCount, CreatedAt: t.CreatedAt,
			IssueKey: t.IssueKey, ProjectsEnabled: c.projects}
	}
	return out, nil
}

func (c *controller) CreateTeam(ctx context.Context, userID int64, name string) (entity.Team, error) {
	name, err := cleanName(name)
	if err != nil {
		return entity.Team{}, err
	}
	now := c.now()
	team := model.Team{ID: c.ids.NextID(), Name: name, CreatedAt: now, UpdatedAt: now}
	first := model.TeamMember{ID: c.ids.NextID(), TeamID: team.ID, UserID: userID, CreatedAt: now, UpdatedAt: now}
	act := c.activity()
	act.ActorUserID = userID
	if err := c.repo.CreateTeam(ctx, team, first, act); err != nil {
		return entity.Team{}, err
	}
	c.emit(ctx, entity.ActionTeamCreate, userID, 0, team.ID)
	return entity.Team{ID: team.ID, Name: name, Version: 1, MemberCount: 1, CreatedAt: now, ProjectsEnabled: c.projects}, nil
}

// member is base.ErrNotFound unless the account is in the team.
func (c *controller) member(ctx context.Context, userID, teamID int64) error {
	_, err := c.repo.GetTeamMember(ctx, teamID, userID)
	return err
}

// team is the team as its members see it.
func (c *controller) team(ctx context.Context, teamID int64) (entity.Team, error) {
	t, err := c.repo.GetTeam(ctx, teamID)
	if err != nil {
		return entity.Team{}, err
	}
	n, err := c.repo.CountTeamMembers(ctx, teamID)
	if err != nil {
		return entity.Team{}, err
	}
	return entity.Team{ID: t.ID, Name: t.Name, Version: t.Version, MemberCount: n, CreatedAt: t.CreatedAt,
		IssueKey: t.IssueKey, ProjectsEnabled: c.projects}, nil
}

func (c *controller) GetTeam(ctx context.Context, userID, teamID int64) (entity.Team, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return entity.Team{}, err
	}
	return c.team(ctx, teamID)
}

// version is the team's version now; base.ErrNotFound when it is gone.
func (c *controller) version(ctx context.Context, teamID int64) (int64, error) {
	t, err := c.repo.GetTeam(ctx, teamID)
	return t.Version, err
}

// RenameTeam answers the team at the version the rename made, which a
// change landing right after must not move.
func (c *controller) RenameTeam(ctx context.Context, ch entity.TeamChange, name string) (entity.Team, error) {
	name, err := cleanName(name)
	if err != nil {
		return entity.Team{}, err
	}
	next, err := c.repo.RenameTeam(ctx, ch.TeamID, ch.UserID, ch.Version, name, c.activity())
	if err != nil {
		return entity.Team{}, fromRepo(err)
	}
	t, err := c.team(ctx, ch.TeamID)
	if err != nil {
		return entity.Team{}, err
	}
	t.Name, t.Version = name, next
	return t, nil
}

// IssueKeyPattern is a team's issue key: exactly 3 capital letters.
var IssueKeyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// SetIssueKey sets the team's issue key, once: one already set is never
// changed, and asking for it again changes nothing.
func (c *controller) SetIssueKey(ctx context.Context, ch entity.TeamChange, key string) (entity.Team, error) {
	if !IssueKeyPattern.MatchString(key) {
		return entity.Team{}, teamErr(entity.TeamInvalid, "an issue key is exactly 3 capital letters, like ENG")
	}
	next, err := c.repo.SetTeamIssueKey(ctx, ch.TeamID, ch.UserID, ch.Version, key, c.activity())
	if errors.Is(err, base.ErrIssueKeySet) {
		return entity.Team{}, teamErr(entity.TeamConflict, "the team's issue key is set already and never changes")
	}
	if err != nil {
		return entity.Team{}, fromRepo(err)
	}
	if next == 0 {
		// The team has that key already: nothing changed.
		return c.team(ctx, ch.TeamID)
	}
	c.emit(ctx, entity.ActionTeamIssueKeySet, ch.UserID, 0, ch.TeamID)
	t, err := c.team(ctx, ch.TeamID)
	if err != nil {
		return entity.Team{}, err
	}
	t.Version = next
	return t, nil
}

func (c *controller) DeleteTeam(ctx context.Context, ch entity.TeamChange) error {
	return c.keeping(ctx, base.TeamSkillsLeaving{TeamID: ch.TeamID}, func(keep base.TeamSkillCopies) ([]string, error) {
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
func (c *controller) keeping(ctx context.Context, sel base.TeamSkillsLeaving, change func(base.TeamSkillCopies) ([]string, error)) error {
	for try := 1; ; try++ {
		keep, written, err := c.skills.KeepTeamSkills(ctx, sel)
		if err != nil {
			return err
		}
		purge, err := change(keep)
		if err != nil {
			c.skills.PurgeSkillBlobs(written)
			if errors.Is(err, base.ErrTeamSkillsChanged) {
				if try < keepTries {
					continue
				}
				return teamErr(entity.TeamConflict, "the team's skills kept changing while their copies were made: try again")
			}
			return fromRepo(err)
		}
		c.skills.PurgeSkillBlobs(purge)
		return nil
	}
}

func (c *controller) ListMembers(ctx context.Context, userID, teamID int64) (entity.TeamMembers, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return entity.TeamMembers{}, err
	}
	rows, err := c.repo.ListTeamMembers(ctx, teamID)
	if err != nil {
		return entity.TeamMembers{}, err
	}
	v, err := c.version(ctx, teamID)
	if err != nil {
		return entity.TeamMembers{}, err
	}
	out := entity.TeamMembers{Members: make([]entity.TeamMember, len(rows)), Version: v}
	for i, m := range rows {
		out.Members[i] = entity.TeamMember{UserID: m.UserID, Name: m.Name, Email: m.Email, Picture: m.Picture, JoinedAt: m.CreatedAt}
	}
	return out, nil
}

// RemoveMember leaves the membership checks to the repository, which reads
// them under the team's lock.
func (c *controller) RemoveMember(ctx context.Context, ch entity.TeamChange, memberID int64) (int64, error) {
	var next int64
	tctx, touched := base.WithTouchedIssues(ctx)
	err := c.keeping(ctx, base.TeamSkillsLeaving{TeamID: ch.TeamID, UserID: memberID}, func(keep base.TeamSkillCopies) ([]string, error) {
		n, _, purge, err := c.repo.RemoveTeamMember(tctx, ch.TeamID, ch.UserID, memberID, ch.Version, c.activity(), c.ids.NextID(), keep)
		next = n
		return purge, err
	})
	if err == nil {
		c.projectPartsDropped(ctx, ch.UserID, ch.TeamID)
		c.emitIssues(ctx, ch.UserID, ch.TeamID, touched.IDs())
	}
	return next, err
}

func (c *controller) LeaveTeam(ctx context.Context, ch entity.TeamChange) error {
	_, err := c.RemoveMember(ctx, ch, ch.UserID)
	return err
}

// maxActivities is the most activities one page holds; defaultActivities a
// page that names no limit.
const (
	maxActivities     = 100
	defaultActivities = 20
)

func (c *controller) ListActivities(ctx context.Context, req entity.ListTeamActivitiesRequest) (entity.TeamActivities, error) {
	if err := c.member(ctx, req.UserID, req.TeamID); err != nil {
		return entity.TeamActivities{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultActivities
	}
	rows, err := c.repo.ListTeamActivities(ctx, req.TeamID, min(limit, maxActivities), req.Before)
	if err != nil {
		return entity.TeamActivities{}, err
	}
	v, err := c.version(ctx, req.TeamID)
	if err != nil {
		return entity.TeamActivities{}, err
	}
	out := entity.TeamActivities{Activities: make([]entity.TeamActivity, len(rows)), Version: v}
	for i, r := range rows {
		a := entity.TeamActivity{
			ID: r.ID, Action: r.Action, CreatedAt: r.CreatedAt,
			Actor:   entity.TeamOwner{UserID: r.ActorUserID, Name: r.ActorName, Picture: r.ActorPicture},
			Details: map[string]string{},
		}
		if r.TargetUserID != nil {
			a.Target = entity.TeamOwner{UserID: *r.TargetUserID, Name: r.TargetName, Picture: r.TargetPicture}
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
