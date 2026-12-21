// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package team

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teammodel"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
	"github.com/agentrq/agentrq/backend/audit"
	zlog "github.com/rs/zerolog/log"
)

const (
	// InvitationTTL is how long an invitation can be accepted.
	InvitationTTL = 7 * 24 * time.Hour
	// capWindow is the rolling window both invitation caps count in.
	capWindow = 24 * time.Hour
	// tokenBytes is an invitation token's randomness.
	tokenBytes = 32
	// maxEmail is the longest address an invitation goes to.
	maxEmail = 255
)

var errGone = teamErr(teamentity.TeamGone, "this invitation is no longer valid: ask for a new one")

// HashToken is how an invitation token is stored: its SHA-256, in hex.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// newToken is 32 random bytes, base64url without padding.
func newToken() string {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b) // crypto/rand never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// cleanEmail is a bare address, as typed ("a@b.c", never "Name <a@b.c>"),
// lowercased.
func cleanEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	a, err := mail.ParseAddress(email)
	if err != nil || a.Address != email || len(email) > maxEmail {
		return "", teamErr(teamentity.TeamInvalid, "%q is not an email address", email)
	}
	return strings.ToLower(email), nil
}

// maskEmail keeps an address's first character and its domain:
// "bob@acme.com" is "b***@acme.com".
func maskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return "***"
	}
	return email[:1] + "***" + email[at:]
}

// link is the page that accepts an invitation. The token is in the fragment,
// which browsers never send, so it stays out of every server's logs.
func (c *controller) link(token string) string {
	return c.baseURL + "/invite#" + token
}

// userName is the account's name, or "" when it cannot be read.
func (c *controller) userName(ctx context.Context, userID int64) string {
	us, err := c.accounts.Users(ctx, []int64{userID})
	if err != nil {
		return ""
	}
	return us[userID].Name
}

// CreateInvitation leaves the caller's membership and the invitee check to
// the repository, which reads both under the team's lock.
func (c *controller) CreateInvitation(ctx context.Context, ch teamentity.TeamChange, email string) (teamentity.CreateTeamInvitationResponse, error) {
	if c.maxInvite <= 0 {
		return teamentity.CreateTeamInvitationResponse{}, teamErr(teamentity.TeamForbidden, "invitations are turned off on this server")
	}
	email, err := cleanEmail(email)
	if err != nil {
		return teamentity.CreateTeamInvitationResponse{}, err
	}
	if err := c.licenseRoom(ctx, email); err != nil {
		return teamentity.CreateTeamInvitationResponse{}, err
	}
	team, err := c.repo.GetTeam(ctx, ch.TeamID)
	if err != nil {
		return teamentity.CreateTeamInvitationResponse{}, err
	}
	token, now := newToken(), c.now()
	inv := teammodel.TeamInvitation{
		ID: c.ids.NextID(), TeamID: ch.TeamID, Email: email, InvitedBy: ch.UserID,
		TokenHash: HashToken(token), ExpiresAt: now.Add(InvitationTTL), CreatedAt: now,
	}
	next, err := c.repo.CreateTeamInvitation(ctx, inv, ch.Version, now.Add(-capWindow), int64(c.maxInvite), int64(c.maxByUser), c.activity())
	switch {
	case errors.Is(err, teamrepo.ErrAlreadyTeamMember):
		return teamentity.CreateTeamInvitationResponse{}, teamErr(teamentity.TeamConflict, "%s is already in this team", email)
	case errors.Is(err, teamrepo.ErrInvitationCapReached):
		return teamentity.CreateTeamInvitationResponse{}, teamErr(teamentity.TeamThrottled, "this team has reached its limit of %d invitations per day", c.maxInvite)
	case errors.Is(err, teamrepo.ErrUserInvitationCapReached):
		return teamentity.CreateTeamInvitationResponse{}, teamErr(teamentity.TeamThrottled, "you have reached your limit of %d invitations per day across all your teams", c.maxByUser)
	case errors.Is(err, teamrepo.ErrInvitationPending):
		return teamentity.CreateTeamInvitationResponse{}, teamErr(teamentity.TeamConflict, "%s already has a pending invitation to this team", email)
	case err != nil:
		return teamentity.CreateTeamInvitationResponse{}, fromRepo(err)
	}
	c.emit(ctx, teamentity.CountTeamInvite, ch.UserID, 0)
	inviter := c.userName(ctx, ch.UserID)
	rs := teamentity.CreateTeamInvitationResponse{Invitation: invitationEntity(inv, team.Name, inviter), Link: c.link(token), Version: next}
	if c.mail != nil {
		err := c.mail(ctx, email, inviteSubject(inviter, team.Name), c.inviteBody(team.Name, token))
		if err == nil {
			rs.EmailSent = true
			c.emit(ctx, teamentity.CountTeamInviteEmailSent, ch.UserID, 0)
			return rs, nil
		}
		c.emit(ctx, teamentity.CountTeamInviteEmailFailed, ch.UserID, 0)
		zlog.Warn().Err(err).Int64("invitation", inv.ID).Msg("team invitation email not sent; the inviter has only the link")
	}
	return rs, nil
}

func inviteSubject(inviter, team string) string {
	if inviter == "" {
		inviter = "Someone"
	}
	return fmt.Sprintf("%s invited you to the %s team on AgentRQ", inviter, team)
}

func (c *controller) inviteBody(team, token string) string {
	return fmt.Sprintf("You are invited to join the %s team on AgentRQ.\n\n"+
		"Open this link and sign in with the account of this email address to accept:\n\n%s\n\n"+
		"The link works once and expires in 7 days.\n", team, c.link(token))
}

func invitationEntity(i teammodel.TeamInvitation, team, inviter string) teamentity.TeamInvitation {
	return teamentity.TeamInvitation{
		ID: i.ID, TeamID: i.TeamID, TeamName: team, Email: i.Email,
		InvitedBy: i.InvitedBy, InvitedByName: inviter, CreatedAt: i.CreatedAt, ExpiresAt: i.ExpiresAt,
	}
}

// invitationEntities names each invitation's team and inviter, reading each
// once.
func (c *controller) invitationEntities(ctx context.Context, rows []teammodel.TeamInvitation) ([]teamentity.TeamInvitation, error) {
	teams, names := map[int64]string{}, map[int64]string{}
	out := make([]teamentity.TeamInvitation, len(rows))
	for i, inv := range rows {
		if _, ok := teams[inv.TeamID]; !ok {
			t, err := c.repo.GetTeam(ctx, inv.TeamID)
			if err != nil {
				return nil, err
			}
			teams[inv.TeamID] = t.Name
		}
		if _, ok := names[inv.InvitedBy]; !ok {
			names[inv.InvitedBy] = c.userName(ctx, inv.InvitedBy)
		}
		out[i] = invitationEntity(inv, teams[inv.TeamID], names[inv.InvitedBy])
	}
	return out, nil
}

func (c *controller) ListTeamInvitations(ctx context.Context, userID, teamID int64) (teamentity.TeamInvitations, error) {
	if err := c.member(ctx, userID, teamID); err != nil {
		return teamentity.TeamInvitations{}, err
	}
	rows, err := c.repo.ListTeamInvitations(ctx, teamID, c.now())
	if err != nil {
		return teamentity.TeamInvitations{}, err
	}
	invs, err := c.invitationEntities(ctx, rows)
	if err != nil {
		return teamentity.TeamInvitations{}, err
	}
	v, err := c.version(ctx, teamID)
	return teamentity.TeamInvitations{Invitations: invs, Version: v}, err
}

// RevokeInvitation leaves the caller's membership to the repository, which
// reads it under the team's lock.
func (c *controller) RevokeInvitation(ctx context.Context, ch teamentity.TeamChange, invitationID int64) (int64, error) {
	next, err := c.repo.RevokeTeamInvitation(ctx, ch.TeamID, ch.UserID, ch.Version, invitationID, c.activity())
	if err != nil {
		return next, fromRepo(err)
	}
	c.emit(ctx, teamentity.CountTeamInviteRevoke, ch.UserID, 0)
	return next, nil
}

// expirySweepBatch is the most expired invitations one sweep counts; the
// next sweep takes the rest.
const expirySweepBatch = 500

// CountExpiredInvitations emits one team_invite_expire, as its inviter, for
// each invitation that reached its expiry unaccepted and not revoked before
// it. The repository marks each once, so instances sweeping together never
// count one twice.
func (c *controller) CountExpiredInvitations(ctx context.Context) (int, error) {
	total := 0
	for {
		rows, err := c.repo.MarkExpiredTeamInvitations(ctx, c.now(), expirySweepBatch)
		for _, inv := range rows {
			c.emit(ctx, teamentity.CountTeamInviteExpire, inv.InvitedBy, 0)
		}
		total += len(rows)
		if err != nil || len(rows) < expirySweepBatch {
			return total, err
		}
	}
}

// myEmail is the account's email, lowercased.
func (c *controller) myEmail(ctx context.Context, userID int64) (string, error) {
	us, err := c.accounts.Users(ctx, []int64{userID})
	if err != nil {
		return "", err
	}
	me, ok := us[userID]
	if !ok {
		return "", addon.ErrNotFound
	}
	return strings.ToLower(me.Email), nil
}

func (c *controller) ListMyInvitations(ctx context.Context, userID int64) ([]teamentity.TeamInvitation, error) {
	email, err := c.myEmail(ctx, userID)
	if err != nil {
		return nil, err
	}
	if email == "" {
		return []teamentity.TeamInvitation{}, nil
	}
	rows, err := c.repo.ListInvitationsForEmail(ctx, email, c.now())
	if err != nil {
		return nil, err
	}
	return c.invitationEntities(ctx, rows)
}

// open is nil when the invitation can still be accepted.
func (c *controller) open(inv teammodel.TeamInvitation) error {
	if inv.AcceptedAt != nil || inv.RevokedAt != nil || !c.now().Before(inv.ExpiresAt) {
		return errGone
	}
	return nil
}

// inviterIsMember is errGone when the inviter is no longer in the team, as
// accepting would find.
func (c *controller) inviterIsMember(ctx context.Context, inv teammodel.TeamInvitation) error {
	if err := c.member(ctx, inv.InvitedBy, inv.TeamID); !errors.Is(err, addon.ErrNotFound) {
		return err
	}
	return errGone
}

// byToken is the invitation the token belongs to; addon.ErrNotFound when none
// does.
func (c *controller) byToken(ctx context.Context, token string) (teammodel.TeamInvitation, error) {
	if token == "" {
		return teammodel.TeamInvitation{}, addon.ErrNotFound
	}
	return c.repo.GetTeamInvitationByTokenHash(ctx, HashToken(token))
}

func (c *controller) PreviewInvitation(ctx context.Context, userID int64, token string) (teamentity.TeamInvitationPreview, error) {
	inv, err := c.byToken(ctx, token)
	if err != nil {
		return teamentity.TeamInvitationPreview{}, err
	}
	if err := c.open(inv); err != nil {
		return teamentity.TeamInvitationPreview{}, err
	}
	if err := c.inviterIsMember(ctx, inv); err != nil {
		return teamentity.TeamInvitationPreview{}, err
	}
	team, err := c.repo.GetTeam(ctx, inv.TeamID)
	if err != nil {
		return teamentity.TeamInvitationPreview{}, err
	}
	email, err := c.myEmail(ctx, userID)
	if err != nil {
		return teamentity.TeamInvitationPreview{}, err
	}
	return teamentity.TeamInvitationPreview{
		TeamID: team.ID, TeamName: team.Name, InvitedByName: c.userName(ctx, inv.InvitedBy),
		Email: maskEmail(inv.Email), EmailMatches: email == inv.Email, ExpiresAt: inv.ExpiresAt,
	}, nil
}

func (c *controller) AcceptInvitation(ctx context.Context, userID int64, token string) (teamentity.Team, error) {
	inv, err := c.byToken(ctx, token)
	if err != nil {
		return teamentity.Team{}, err
	}
	if err := c.open(inv); err != nil {
		return teamentity.Team{}, err
	}
	email, err := c.myEmail(ctx, userID)
	if err != nil {
		return teamentity.Team{}, err
	}
	if email != inv.Email {
		return teamentity.Team{}, teamErr(teamentity.TeamForbidden, "this invitation is for %s: sign in with that account", maskEmail(inv.Email))
	}
	return c.accept(ctx, userID, inv)
}

// mine is the invitation to the account's email; addon.ErrNotFound when it is
// someone else's, or there is none.
func (c *controller) mine(ctx context.Context, userID, invitationID int64) (teammodel.TeamInvitation, error) {
	inv, err := c.repo.GetTeamInvitation(ctx, invitationID)
	if err != nil {
		return inv, err
	}
	email, err := c.myEmail(ctx, userID)
	if err != nil {
		return inv, err
	}
	if email != inv.Email {
		return inv, addon.ErrNotFound
	}
	return inv, nil
}

func (c *controller) AcceptInvitationByID(ctx context.Context, userID, invitationID int64) (teamentity.Team, error) {
	inv, err := c.mine(ctx, userID, invitationID)
	if err != nil {
		return teamentity.Team{}, err
	}
	if err := c.open(inv); err != nil {
		return teamentity.Team{}, err
	}
	return c.accept(ctx, userID, inv)
}

// accept joins the account to the invitation's team, unless already in it.
func (c *controller) accept(ctx context.Context, userID int64, inv teammodel.TeamInvitation) (teamentity.Team, error) {
	act := c.activity()
	member := teammodel.TeamMember{ID: c.ids.NextID(), TeamID: inv.TeamID, UserID: userID, CreatedAt: act.CreatedAt, UpdatedAt: act.CreatedAt}
	if err := c.repo.AcceptTeamInvitation(ctx, inv.ID, member, act.CreatedAt, int64(c.maxTeams), act); err != nil {
		if errors.Is(err, teamrepo.ErrInvitationNotPending) {
			return teamentity.Team{}, errGone
		}
		return teamentity.Team{}, c.teamCap(err)
	}
	c.emit(ctx, teamentity.CountTeamJoin, userID, 0)
	// Audited here, once the membership is in, so a failed read below cannot
	// leave it unrecorded; by token or by id alike.
	auditInvitation(ctx, teamentity.AuditTeamInvitationAccept, inv)
	return c.GetTeam(ctx, userID, inv.TeamID)
}

func (c *controller) DeclineInvitation(ctx context.Context, userID, invitationID int64) error {
	inv, err := c.mine(ctx, userID, invitationID)
	if err != nil {
		return err
	}
	if inv.AcceptedAt != nil || inv.RevokedAt != nil {
		return errGone
	}
	act := c.activity()
	act.ActorUserID = userID
	err = c.repo.DeclineTeamInvitation(ctx, inv.TeamID, inv.ID, act)
	if errors.Is(err, teamrepo.ErrInvitationNotPending) {
		return errGone
	}
	if err != nil {
		return err
	}
	c.emit(ctx, teamentity.CountTeamInviteDecline, userID, 0)
	auditInvitation(ctx, teamentity.AuditTeamInvitationDecline, inv)
	return nil
}

// auditInvitation writes the audit line of the signed-in person's answer to
// inv, naming the team it opens or keeps shut.
func auditInvitation(ctx context.Context, a audit.Action, inv teammodel.TeamInvitation) {
	audit.SuccessFromContext(ctx, a).Str("team_id", monoflake.ID(inv.TeamID).String()).
		Str("invitation_id", monoflake.ID(inv.ID).String()).Msg("team access changed")
}

// licenseRoom refuses an invitation to an address with no account when the
// license's accounts are all taken, or held by open invitations: an
// invitation is an account to be, and accepting it must not fail later.
func (c *controller) licenseRoom(ctx context.Context, email string) error {
	seats, err := c.accounts.Seats(ctx)
	if err != nil {
		return err
	}
	if seats.Max <= 0 {
		return nil
	}
	switch _, err := c.accounts.UserByEmail(ctx, email); {
	case err == nil:
		return nil // an account already holds its seat
	case !errors.Is(err, addon.ErrNotFound):
		return err
	}
	invited, err := c.repo.InvitedSeats(ctx, email, c.now())
	if err != nil {
		return fromRepo(err)
	}
	if seats.Taken+invited >= int64(seats.Max) {
		return teamErr(teamentity.TeamForbidden, "this server's license allows %d accounts, and every one is taken or invited", seats.Max)
	}
	return nil
}
