// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"strconv"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// registerTeamRoutes adds teams, their members, invitations and activity,
// the account's own invitations, and the sharing of a workspace or a Pano
// doc with a team.
// Every change sends the team's version it was made from: in its body, or
// as ?version= on a DELETE.
func (h *handler) registerTeamRoutes() {
	r := h.router.Group("/teams")
	r.Get("", h.listTeams())
	r.Post("", h.createTeam())
	r.Get("/:teamId", h.getTeam())
	r.Patch("/:teamId", h.renameTeam())
	r.Delete("/:teamId", h.deleteTeam())
	r.Get("/:teamId/members", h.listTeamMembers())
	r.Delete("/:teamId/members/:userId", h.removeTeamMember())
	r.Post("/:teamId/leave", h.leaveTeam())
	r.Get("/:teamId/invitations", h.listTeamInvitations())
	r.Post("/:teamId/invitations", h.createTeamInvitation())
	r.Delete("/:teamId/invitations/:invitationId", h.revokeTeamInvitation())
	r.Get("/:teamId/activities", h.listTeamActivities())

	i := h.router.Group("/invitations")
	i.Get("", h.listMyInvitations())
	i.Post("/preview", h.previewInvitation())
	i.Post("/accept", h.acceptInvitation())
	i.Post("/:invitationId/accept", h.acceptInvitationByID())
	i.Post("/:invitationId/decline", h.declineInvitation())

	h.router.Get("/workspaces/:id/shares", h.listWorkspaceShares())
	h.router.Put("/workspaces/:id/shares/:teamId", h.shareWorkspace())
	h.router.Delete("/workspaces/:id/shares/:teamId", h.unshareWorkspace())
	h.router.Get("/teams/:teamId/team-workspaces/:teamWorkspaceId", h.getTeamWorkspace())
	h.router.Put("/teams/:teamId/team-workspaces/:teamWorkspaceId", h.setTeamWorkspace())
	h.router.Get("/pano/:id/shares", h.listPanoDocShares())
	h.router.Put("/pano/:id/shares/:teamId", h.sharePanoDoc())
	h.router.Delete("/pano/:id/shares/:teamId", h.unsharePanoDoc())
}

// teamError answers a refused team request. A skill refused in team mode
// is answered as the skills routes answer it.
func teamError(c fiber.Ctx, err error) error {
	b, status := teamErrorBody(err)
	c.Set(_headerContentType, _mimeJSON)
	return c.Status(status).Send(b)
}

// teamErrorBody is the body and status a team error is answered with.
func teamErrorBody(err error) ([]byte, int) {
	var se *crud.SkillError
	var rf *addon.Refusal
	if errors.As(err, &se) || errors.As(err, &rf) {
		return skillErrorBody(err)
	}
	var ve *entity.TeamVersionError
	if errors.As(err, &ve) {
		return mapper.FromTeamVersionErrorToHTTPResponse(ve), fiber.StatusConflict
	}
	b, status := mapper.FromErrorToHTTPResponse(err)
	if status >= fiber.StatusInternalServerError {
		zlog.Error().Err(err).Msg("teams")
	}
	return b, status
}

// pathIDs reads the named base62 ids from the path; false when one is not an
// id.
func pathIDs(c fiber.Ctx, names ...string) ([]int64, bool) {
	ids := make([]int64, len(names))
	for i, name := range names {
		if ids[i] = monoflake.IDFromBase62(c.Params(name)).Int64(); ids[i] == 0 {
			return nil, false
		}
	}
	return ids, true
}

// teamRoute answers a request on the ids in its path, with fn's body or
// error. A path id that is not one answers 400.
func teamRoute(names []string, fn func(c fiber.Ctx, ids []int64) ([]byte, error)) fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, names...)
		if !ok {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		b, err := fn(c, ids)
		if err == errBadRequest {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		if err != nil {
			return teamError(c, err)
		}
		if b == nil {
			return c.SendStatus(fiber.StatusNoContent)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(b)
	}
}

// auditedTeamRoute is teamRoute, auditing a when fn succeeds, with the
// path's ids under fields, one for each of names in order.
func auditedTeamRoute(a audit.Action, names, fields []string, fn func(c fiber.Ctx, ids []int64) ([]byte, error)) fiber.Handler {
	return teamRoute(names, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		b, err := fn(c, ids)
		if err == nil {
			e := auditOK(c, a)
			for i, field := range fields {
				e = e.Str(field, c.Params(names[i]))
			}
			e.Msg("team access changed")
		}
		auditTeamRefusal(c, a, err)
		return b, err
	})
}

// auditTeamRefusal writes the audit line of a change to who can reach a team
// that was refused: a non-member probing a team answers 404 like any id that
// is not there, and the trail keeps it. A server error is no refusal, and a
// malformed request reaches no team.
func auditTeamRefusal(c fiber.Ctx, a audit.Action, err error) {
	if err == nil || err == errBadRequest {
		return
	}
	_, status := teamErrorBody(err)
	reason, refused := teamRefusalReasons[status]
	if !refused {
		return
	}
	e := auditFailed(c, a, reason)
	if id := c.Params("teamId"); id != "" {
		e = e.Str("team_id", id)
	}
	e.Msg("team access change refused")
}

// teamRefusalReasons are the reason codes of the statuses a team route
// refuses with.
var teamRefusalReasons = map[int]string{
	fiber.StatusBadRequest:      "invalid",
	fiber.StatusForbidden:       "forbidden",
	fiber.StatusNotFound:        "not_found",
	fiber.StatusConflict:        "conflict",
	fiber.StatusGone:            "gone",
	fiber.StatusTooManyRequests: "rate_limited",
	fiber.StatusPaymentRequired: "limit_reached",
}

// body reads the request's JSON body into v; errBadRequest when it is not
// JSON.
func body(c fiber.Ctx, v any) error {
	if !mapper.FromHTTPRequestToTeamRequestView(c.Body(), v) {
		return errBadRequest
	}
	return nil
}

// change is the team change a request makes from the version it sends,
// which a team's versions start at 1; errBadRequest when it sends none.
func change(c fiber.Ctx, teamID, version int64) (entity.TeamChange, error) {
	if version < 1 {
		return entity.TeamChange{}, errBadRequest
	}
	return entity.TeamChange{UserID: sessionUser(c), TeamID: teamID, Version: version}, nil
}

// bodyChange is change from the version in the JSON body.
func bodyChange(c fiber.Ctx, teamID int64) (entity.TeamChange, error) {
	var rq view.TeamVersionRequest
	if err := body(c, &rq); err != nil {
		return entity.TeamChange{}, err
	}
	return change(c, teamID, rq.Version)
}

// queryChange is change from ?version=, as a DELETE sends it.
func queryChange(c fiber.Ctx, teamID int64) (entity.TeamChange, error) {
	v, _ := strconv.ParseInt(c.Query("version"), 10, 64)
	return change(c, teamID, v)
}

var (
	teamPathNone         = []string{}
	teamPathTeam         = []string{"teamId"}
	teamPathMember       = []string{"teamId", "userId"}
	teamPathInvitation   = []string{"teamId", "invitationId"}
	teamPathMyInvitation = []string{"invitationId"}
	teamPathShare        = []string{"id", "teamId"}
	teamPathWorkspace    = []string{"id"}
	teamPathTeamWS       = []string{"teamId", "teamWorkspaceId"}
)

// The audit fields a path's ids are written under, in the path's order.
var (
	auditTeam       = []string{"team_id"}
	auditMember     = []string{"team_id", "target_user_id"}
	auditInvitation = []string{"team_id", "invitation_id"}
	auditWorkspace  = []string{"workspace_id", "team_id"}
	auditPanoDoc    = []string{"pano_doc_id", "team_id"}
)

func (h *handler) listTeams() fiber.Handler {
	return teamRoute(teamPathNone, func(c fiber.Ctx, _ []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		teams, err := h.teams.ListTeams(ctx, sessionUser(c))
		return mapper.FromTeamEntitiesToHTTPResponse(teams), err
	})
}

func (h *handler) createTeam() fiber.Handler {
	return func(c fiber.Ctx) error {
		var rq view.TeamNameRequest
		if body(c, &rq) != nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		team, err := h.teams.CreateTeam(ctx, sessionUser(c), rq.Name)
		if err != nil {
			return teamError(c, err)
		}
		auditOK(c, audit.TeamCreate).Str("team_id", monoflake.ID(team.ID).String()).Msg("team access changed")
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromTeamEntityToHTTPResponse(team))
	}
}

func (h *handler) getTeam() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		team, err := h.teams.GetTeam(ctx, sessionUser(c), ids[0])
		return mapper.FromTeamEntityToHTTPResponse(team), err
	})
}

func (h *handler) renameTeam() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		var rq view.TeamNameRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ch, err := change(c, ids[0], rq.Version)
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		team, err := h.teams.RenameTeam(ctx, ch, rq.Name)
		return mapper.FromTeamEntityToHTTPResponse(team), err
	})
}

func (h *handler) deleteTeam() fiber.Handler {
	return auditedTeamRoute(audit.TeamDelete, teamPathTeam, auditTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.teams.DeleteTeam(ctx, ch)
	})
}

func (h *handler) listTeamMembers() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		members, err := h.teams.ListMembers(ctx, sessionUser(c), ids[0])
		return mapper.FromTeamMembersEntityToHTTPResponse(members), err
	})
}

// removeTeamMember answers the team's version, or no content when the
// caller removed themself: they no longer see the team.
func (h *handler) removeTeamMember() fiber.Handler {
	return auditedTeamRoute(audit.TeamMemberRemove, teamPathMember, auditMember, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		v, err := h.teams.RemoveMember(ctx, ch, ids[1])
		if err != nil || ids[1] == ch.UserID {
			return nil, err
		}
		return mapper.FromTeamVersionToHTTPResponse(v), nil
	})
}

func (h *handler) leaveTeam() fiber.Handler {
	return auditedTeamRoute(audit.TeamLeave, teamPathTeam, auditTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := bodyChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		return nil, h.teams.LeaveTeam(ctx, ch)
	})
}

func (h *handler) listTeamInvitations() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		invs, err := h.teams.ListTeamInvitations(ctx, sessionUser(c), ids[0])
		return mapper.FromTeamInvitationsEntityToHTTPResponse(invs), err
	})
}

// createTeamInvitation answers 201 with the invitation, whether or not the
// address has an account.
func (h *handler) createTeamInvitation() fiber.Handler {
	return func(c fiber.Ctx) error {
		ids, ok := pathIDs(c, teamPathTeam...)
		var rq view.CreateTeamInvitationRequest
		if !ok || body(c, &rq) != nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ch, err := change(c, ids[0], rq.Version)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.teams.CreateInvitation(ctx, ch, rq.Email)
		if err != nil {
			return teamError(c, err)
		}
		auditOK(c, audit.TeamInvitationCreate).Str("team_id", c.Params("teamId")).
			Str("invitation_id", monoflake.ID(rs.Invitation.ID).String()).Msg("team access changed")
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromCreateTeamInvitationEntityToHTTPResponse(rs))
	}
}

func (h *handler) revokeTeamInvitation() fiber.Handler {
	return auditedTeamRoute(audit.TeamInvitationRevoke, teamPathInvitation, auditInvitation, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[0])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		v, err := h.teams.RevokeInvitation(ctx, ch, ids[1])
		return mapper.FromTeamVersionToHTTPResponse(v), err
	})
}

// listTeamActivities pages the team's activity: ?limit= of them, older than
// the activity ?before= names.
func (h *handler) listTeamActivities() fiber.Handler {
	return teamRoute(teamPathTeam, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		rq := entity.ListTeamActivitiesRequest{UserID: sessionUser(c), TeamID: ids[0]}
		rq.Limit, _ = strconv.Atoi(c.Query("limit"))
		if b := c.Query("before"); b != "" {
			if rq.Before = monoflake.IDFromBase62(b).Int64(); rq.Before == 0 {
				return nil, errBadRequest
			}
		}
		ctx, cancel := newContext(c)
		defer cancel()
		as, err := h.teams.ListActivities(ctx, rq)
		return mapper.FromTeamActivitiesEntityToHTTPResponse(as), err
	})
}

func (h *handler) listMyInvitations() fiber.Handler {
	return teamRoute(teamPathNone, func(c fiber.Ctx, _ []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		invs, err := h.teams.ListMyInvitations(ctx, sessionUser(c))
		return mapper.FromTeamInvitationEntitiesToHTTPResponse(invs), err
	})
}

func (h *handler) previewInvitation() fiber.Handler {
	return teamRoute(teamPathNone, func(c fiber.Ctx, _ []int64) ([]byte, error) {
		var rq view.TeamInvitationTokenRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		p, err := h.teams.PreviewInvitation(ctx, sessionUser(c), rq.Token)
		return mapper.FromTeamInvitationPreviewEntityToHTTPResponse(p), err
	})
}

func (h *handler) acceptInvitation() fiber.Handler {
	return teamRoute(teamPathNone, func(c fiber.Ctx, _ []int64) ([]byte, error) {
		var rq view.TeamInvitationTokenRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		team, err := h.teams.AcceptInvitation(ctx, sessionUser(c), rq.Token)
		auditTeamRefusal(c, audit.TeamInvitationAccept, err)
		return mapper.FromTeamEntityToHTTPResponse(team), err
	})
}

func (h *handler) acceptInvitationByID() fiber.Handler {
	// Its success line is the team controller's, which knows the team.
	return teamRoute(teamPathMyInvitation, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		team, err := h.teams.AcceptInvitationByID(ctx, sessionUser(c), ids[0])
		auditTeamRefusal(c, audit.TeamInvitationAccept, err)
		return mapper.FromTeamEntityToHTTPResponse(team), err
	})
}

func (h *handler) declineInvitation() fiber.Handler {
	// Its success line is the team controller's, which knows the team.
	return teamRoute(teamPathMyInvitation, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		err := h.teams.DeclineInvitation(ctx, sessionUser(c), ids[0])
		auditTeamRefusal(c, audit.TeamInvitationDecline, err)
		return nil, err
	})
}

func (h *handler) listWorkspaceShares() fiber.Handler {
	return teamRoute(teamPathWorkspace, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		shares, err := h.teams.ListShares(ctx, sessionUser(c), ids[0])
		return mapper.FromWorkspaceShareEntitiesToHTTPResponse(shares), err
	})
}

func (h *handler) shareWorkspace() fiber.Handler {
	return auditedTeamRoute(audit.WorkspaceShare, teamPathShare, auditWorkspace, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		var rq view.ShareWorkspaceRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ch, err := change(c, ids[1], rq.Version)
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		s, err := h.teams.ShareWorkspace(ctx, ch, ids[0], mapper.FromShareWorkspaceRequestViewToSharedPartsEntity(rq))
		return mapper.FromWorkspaceShareEntityToHTTPResponse(s), err
	})
}

func (h *handler) getTeamWorkspace() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		tw, err := h.teams.GetTeamWorkspaceTexts(ctx, sessionUser(c), ids[0], ids[1])
		return mapper.FromTeamWorkspaceTextsEntityToHTTPResponse(tw), err
	})
}

func (h *handler) setTeamWorkspace() fiber.Handler {
	return teamRoute(teamPathTeamWS, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		var rq view.SetTeamWorkspaceRequest
		if err := body(c, &rq); err != nil {
			return nil, err
		}
		ch, err := change(c, ids[0], rq.Version)
		if err != nil {
			return nil, err
		}
		set, ok := mapper.FromSetTeamWorkspaceRequestViewToEntity(ids[1], rq)
		if !ok {
			return nil, errBadRequest
		}
		ctx, cancel := newContext(c)
		defer cancel()
		tw, err := h.teams.SetTeamWorkspaceTexts(ctx, ch, set)
		return mapper.FromTeamWorkspaceTextsEntityToHTTPResponse(tw), err
	})
}

func (h *handler) unshareWorkspace() fiber.Handler {
	return auditedTeamRoute(audit.WorkspaceUnshare, teamPathShare, auditWorkspace, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[1])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		v, err := h.teams.UnshareWorkspace(ctx, ch, ids[0])
		return mapper.FromTeamVersionToHTTPResponse(v), err
	})
}

func (h *handler) listPanoDocShares() fiber.Handler {
	return teamRoute(teamPathWorkspace, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ctx, cancel := newContext(c)
		defer cancel()
		shares, err := h.teams.ListPanoShares(ctx, sessionUser(c), ids[0])
		return mapper.FromPanoDocShareEntitiesToHTTPResponse(shares), err
	})
}

func (h *handler) sharePanoDoc() fiber.Handler {
	return auditedTeamRoute(audit.PanoShare, teamPathShare, auditPanoDoc, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := bodyChange(c, ids[1])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		s, err := h.teams.SharePanoDoc(ctx, ch, ids[0])
		return mapper.FromPanoDocShareEntityToHTTPResponse(s), err
	})
}

func (h *handler) unsharePanoDoc() fiber.Handler {
	return auditedTeamRoute(audit.PanoUnshare, teamPathShare, auditPanoDoc, func(c fiber.Ctx, ids []int64) ([]byte, error) {
		ch, err := queryChange(c, ids[1])
		if err != nil {
			return nil, err
		}
		ctx, cancel := newContext(c)
		defer cancel()
		v, err := h.teams.UnsharePanoDoc(ctx, ch, ids[0])
		return mapper.FromTeamVersionToHTTPResponse(v), err
	})
}
