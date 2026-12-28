// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlaunch"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

const (
	_routePathMachineSessions  = "/machines/:id/sessions"
	_routePathSession          = "/sessions/:id"
	_routePathSessionRestart   = "/sessions/:id/restart"
	_routePathSessionInterrupt = "/sessions/:id/interrupt"
	// Deliberately a child of the socket's own path rather than a sibling.
	// The socket lives on the stdlib mux, which matches exact paths only, so
	// this longer path falls through to Fiber — see the routing note in
	// backend/AGENTS.md, where getting this wrong hangs the request instead of
	// failing it.
	_routePathSessionTerminalTicket = "/sessions/:id/terminal/ticket"
)

func (h *handler) registerSessionRoutes() {
	h.router.Get(_routePathMachineSessions, h.listSessions()).Name("machine_session:list")
	h.router.Get(_routePathSession, h.getSession()).Name("session:read")
	h.router.Delete(_routePathSession, h.killSession()).Name("session:delete")
	h.router.Post(_routePathSessionRestart, h.restartSession()).Name("session:restart")
	h.router.Post(_routePathSessionInterrupt, h.interruptSession()).Name("session_terminal:create")
	h.router.Post(_routePathSessionTerminalTicket, h.terminalTicket()).Name("session_terminal:create")
}

// terminalTicket mints the credential a page presents to the terminal socket.
//
// The socket cannot read the `at` cookie in every build that has one. Every
// other API call the frontend makes is a same-origin relative URL, which is
// what lets the desktop app forward it through its app:// handler with the
// cookie attached in the main process. A WebSocket cannot be forwarded that
// way — Electron's handler does not intercept upgrades — so the socket URL is
// absolute, the upgrade is cross-site, and the browser withholds a
// SameSite=Lax cookie from it. The desktop terminal therefore never connected
// at all.
//
// This route is an ordinary cookie-authenticated POST, so it goes through that
// forwarding like everything else, and hands back a credential the page can
// present explicitly. The authorisation is the read below and nothing else:
// whoever may see this session may watch its terminal, which is the same rule
// the socket applies.
func (h *handler) terminalTicket() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		userID := signedin.AccountID(c)

		// Scoped to the caller, and read before anything is minted: this is
		// what decides whether they may watch this session at all. A ticket
		// minted first and checked later would be a credential that existed,
		// however briefly, without a reason.
		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{
			UserID:    userID,
			SessionID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// The numeric form, because that is what the socket has: its router
		// hands it a uint64 and it never sees the base62 spelling. Derived on
		// both sides from the same decode rather than round-tripped through
		// base62, so the two cannot disagree about what this session is
		// called.
		sessionID := strconv.FormatInt(monoflake.IDFromBase62(rs.Session.ID).Int64(), 10)

		ticket, err := h.tokenSvc.CreateTerminalTicket(signedin.PersonID(c), userID, sessionID)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		auditOK(c, audit.MachineTerminalTicketIssue).Str("session_id", rs.Session.ID).Str("workspace_id", rs.Session.WorkspaceID).
			Msg("terminal ticket issued")

		return c.JSON(entity.TerminalTicketResponse{
			Ticket:    ticket,
			ExpiresIn: int(auth.TerminalTicketTTL.Seconds()),
		})
	}
}

// getSession returns one session.
//
// The terminal page reads this so it can say what it is showing — which agent,
// in which workspace, and whether it is still running. Without it the page can
// only show a rectangle and hope, and a session that has ended is
// indistinguishable from one that is quiet.
func (h *handler) getSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{
			UserID:    signedin.AccountID(c),
			SessionID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.JSON(rs)
	}
}

// listSessions returns a machine's sessions, newest first.
func (h *handler) listSessions() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.ListSessions(ctx, entity.ListSessionsRequest{
			UserID:    signedin.AccountID(c),
			MachineID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.JSON(rs)
	}
}

// restartSession stops a session's agent and starts it again as a new session
// in its place, through the launcher the supervisor's restartAgent uses too.
func (h *handler) restartSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)

		// The new terminal's size; without one it keeps the old one's.
		var payload struct {
			Cols uint16 `json:"cols,omitempty"`
			Rows uint16 `json:"rows,omitempty"`
		}
		if len(c.Body()) > 0 {
			if err := c.Bind().Body(&payload); err != nil {
				c.Status(http.StatusUnprocessableEntity)
				return c.Send(_invalidPayload)
			}
		}

		ctx, cancel := newContext(c)
		defer cancel()

		session, err := h.launcher.Restart(ctx, agentlaunch.RestartRequest{
			UserID:    signedin.AccountID(c),
			SessionID: c.Params("id"),
			Cols:      payload.Cols,
			Rows:      payload.Rows,
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		c.Status(http.StatusAccepted)
		return c.JSON(session)
	}
}

// replacement is the session to stop for s: s itself, or what a restart put in
// its place before the wish to stop it was saved, which then was saved on no
// row. A wish saved first keeps the restart from replacing it.
func (h *handler) replacement(ctx context.Context, userID string, s entity.SessionView) entity.SessionView {
	if _, err := h.crud.GetSession(ctx, entity.GetSessionRequest{UserID: userID, SessionID: s.ID}); !errors.Is(err, entity.ErrNotFound) {
		return s
	}
	active, err := h.crud.ActiveSessionsForWorkspace(ctx, entity.ActiveSessionRequest{
		UserID:      userID,
		WorkspaceID: s.WorkspaceID,
		Agent:       entity.SessionAgent(s.Kind, s.Agent),
	})
	if err != nil || len(active.Sessions) == 0 {
		return s
	}
	h.crud.KeepStopped(ctx, userID, active.Sessions[0])
	return active.Sessions[0]
}

// killSession asks the daemon to end a session.
//
// It answers once the daemon says the agent ended, or why it did not, and for
// a daemon too old to say once it is asked.
//
// The row is not marked killed here. The daemon reports what actually
// happened, and a row that says "killed" for a process still running would be
// worse than one that takes a moment to catch up — the kill switch people
// trust is the one that never lies about having worked.
func (h *handler) killSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		userID := signedin.AccountID(c)

		// Read first, scoped to the caller: this is what decides whether they
		// may touch this session at all, and it also names the machine to send
		// the request to.
		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{
			UserID:    userID,
			SessionID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		if machinectrl.SessionTerminal(rs.Session.Status) {
			// Already over. Answered as success rather than as an error: the
			// caller asked for it to be dead, and it is.
			c.Status(http.StatusNoContent)
			return nil
		}

		h.crud.KeepStopped(ctx, userID, rs.Session)
		rs.Session = h.replacement(ctx, userID, rs.Session)
		machineID := monoflake.IDFromBase62(rs.Session.MachineID).Int64()
		err = machinectrl.Stop(ctx, h.machineRegistry, machineID, rs.Session.ID)
		// Unanswered, the kill was sent all the same and may well have
		// worked: counted and audited as sent, and answered as unconfirmed.
		unanswered := errors.Is(err, machinectrl.ErrStopUnanswered)
		if err != nil && !unanswered {
			status, msg := http.StatusBadGateway, err.Error()
			var still *machinectrl.StillRunningError
			switch {
			case errors.As(err, &still):
				status = http.StatusConflict
			case errors.Is(err, machinectrl.ErrNoConnections):
				status = http.StatusServiceUnavailable
			case errors.Is(err, machinectrl.ErrNotConnected):
				status, msg = http.StatusConflict, "that machine is not connected"
			}
			c.Status(status)
			return c.Send(mapper.FromMessageToHTTPResponse(msg, status))
		}

		// Counted only when the stop did not fail. A kill that was refused above
		// never happened, and counting the attempt
		// would make the number mean something else.
		h.crud.RecordSessionKill(ctx, entity.RecordSessionKillRequest{
			UserID:      userID,
			WorkspaceID: rs.Session.WorkspaceID,
			SessionID:   rs.Session.ID,
			Kind:        rs.Session.Kind,
		})
		// The same line as a stop asked through CoreMCP, which goes through
		// agentlaunch and writes its own: one line for each stop.
		line := auditOK(c, audit.MachineTerminalStop).Str("session_id", rs.Session.ID).Str("workspace_id", rs.Session.WorkspaceID).
			Str("machine_id", rs.Session.MachineID)
		if unanswered {
			line = line.Bool("confirmed", false)
		}
		line.Msg("terminal stopped")
		if unanswered {
			c.Status(http.StatusBadGateway)
			return c.Send(mapper.FromMessageToHTTPResponse(err.Error(), http.StatusBadGateway))
		}
		c.Status(http.StatusAccepted)
		return nil
	}
}

// interruptSession types Esc into a running session's terminal, for whoever
// may open it.
func (h *handler) interruptSession() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.GetSession(ctx, entity.GetSessionRequest{
			UserID:    signedin.AccountID(c),
			SessionID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		err = machinectrl.Interrupt(h.machineRegistry, monoflake.IDFromBase62(rs.Session.MachineID).Int64(), rs.Session.ID, rs.Session.Status)
		if err != nil {
			status, msg := http.StatusBadGateway, err.Error()
			switch {
			case errors.Is(err, machinectrl.ErrCannotInterrupt), errors.Is(err, machinectrl.ErrStopped):
				status = http.StatusConflict
			case errors.Is(err, machinectrl.ErrNoConnections):
				status = http.StatusServiceUnavailable
			case errors.Is(err, machinectrl.ErrNotConnected):
				status, msg = http.StatusConflict, "that machine is not connected"
			}
			c.Status(status)
			return c.Send(mapper.FromMessageToHTTPResponse(msg, status))
		}
		auditOK(c, audit.MachineTerminalInterrupt).Str("session_id", rs.Session.ID).Str("workspace_id", rs.Session.WorkspaceID).
			Str("machine_id", rs.Session.MachineID).Msg("terminal interrupt sent")
		c.Status(http.StatusAccepted)
		return nil
	}
}
