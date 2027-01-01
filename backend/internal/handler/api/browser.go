// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/audit"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// A child of the socket's path, so the stdlib mux's exact match on
// /browser/connect leaves it to Fiber.
const _routePathBrowserTicket = "/browser/ticket"

func (h *handler) registerBrowserRoutes() {
	h.router.Post(_routePathBrowserTicket, h.browserTicket()).Name("browser_ticket:create")
}

// browserTicket mints the credential the Chrome extension presents to the
// browser socket: the extension's origin never receives the `at` cookie, and
// this cookie-authenticated POST is how it trades the cookie for one.
func (h *handler) browserTicket() fiber.Handler {
	return func(c fiber.Ctx) error {
		// The extension does not yet work on an account not the person's own.
		if signedin.AccountID(c) != signedin.PersonID(c) {
			return refuseAccount(c, fiber.StatusForbidden, auth.ErrOwnAccountOnly.Error())
		}
		ticket, err := h.tokenSvc.CreateBrowserTicket(signedin.PersonID(c), signedin.AccountID(c))
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		// A credential for the browser socket: who got one, never the ticket.
		auditOK(c, audit.AccountBrowserTicketIssue).Msg("browser ticket issued")
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromBrowserTicketToHTTPResponse(ticket, int(auth.BrowserTicketTTL.Seconds())))
	}
}
