// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"

	_crud "github.com/agentrq/agentrq/backend/internal/controller/crud"
	machinectrl "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/agentrq/agentrq/daemon/wire"
)

const (
	_routePathMachines       = "/machines"
	_routePathMachineEnrol   = "/machines/enroll"
	_routePathMachineCodes   = "/machines/codes"
	_routePathMachineUpdate  = "/machines/:id/update"
	_routePathMachineRestart = "/machines/:id/restart"
	_routePathMachineConfirm = "/machines/:id/confirm"
)

// registerPublicMachineRoutes exposes the one machine route that cannot be
// authenticated.
//
// **It must be registered before h.router.Use(h.authMiddleware()).** Order is
// what makes a route public here, not a flag on the route — registering this
// after the middleware would put it behind a session cookie, and a daemon
// enrolling for the first time does not have one. That is the whole point of a
// code: it is the credential, and it is the only one the caller has.
func (h *handler) registerPublicMachineRoutes() {
	h.router.Post(_routePathMachineEnrol, h.enrolMachine())
}

// registerMachineRoutes exposes the routes a signed-in person uses.
func (h *handler) registerMachineRoutes() {
	h.router.Post(_routePathMachineCodes, h.createEnrolmentCode()).Name("machine_code:create")
	h.router.Get(_routePathMachines, h.listMachines()).Name("machine:list")
	h.router.Get(_routePathMachines+"/:id", h.getMachine()).Name("machine:read")
	h.router.Patch(_routePathMachines+"/:id", h.updateMachine()).Name("machine:update")
	h.router.Delete(_routePathMachines+"/:id", h.deleteMachine()).Name("machine:delete")
	h.router.Post(_routePathMachineUpdate, h.approveMachineUpdate()).Name("machine_daemon:update")
	h.router.Post(_routePathMachineRestart, h.restartDaemon()).Name("machine_daemon:restart")
	h.router.Post(_routePathMachineConfirm, h.confirmMachine()).Name("machine:confirm")
	h.registerMachineCustomAgentRoutes()
	h.registerMachineAcpGatewayRoutes()
}

// approveMachineUpdate tells a daemon to install the release it offered.
//
// This is the one request in the product that deliberately destroys work in
// progress: the daemon stops every session on that machine, replaces itself,
// and starts them again as new processes with empty terminals. The UI says so
// in those words before it gets here, and the version is required so that
// "yes" means yes to a particular release rather than to whatever the feed
// offers by the time the daemon looks.
//
// The page now sends the version to the restart route instead; this route
// stays for the desktop builds already installed, which bundle a page that
// still calls it.
func (h *handler) approveMachineUpdate() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)

		var payload struct {
			Version string `json:"version"`
		}
		if err := c.Bind().Body(&payload); err != nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		return h.updateDaemon(c, payload.Version)
	}
}

// restartDaemon is the one command the machine page and WebMCP send: with the
// version the daemon offered it updates to that release, which restarts it;
// without one it only restarts. Either stops every session on that machine
// and starts them again. Answers 202: the daemon's next hello is what says it
// came back.
func (h *handler) restartDaemon() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)

		var payload struct {
			Version string `json:"version"`
		}
		if len(c.Body()) > 0 {
			if err := c.Bind().Body(&payload); err != nil {
				c.Status(http.StatusUnprocessableEntity)
				return c.Send(_invalidPayload)
			}
		}
		if payload.Version != "" {
			return h.updateDaemon(c, payload.Version)
		}

		ctx, cancel := newContext(c)
		defer cancel()

		m, err := h.crud.RestartDaemon(ctx, entity.RestartDaemonRequest{
			UserID:    signedin.AccountID(c),
			MachineID: c.Params("id"),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		if !h.commandMachine(c, m.MachineID, m.RunningVersion, wire.CapabilityRestart, wire.OpRestart, struct{}{}) {
			return nil
		}

		// Audited like an update: it stops work somebody may be in the middle of.
		auditOK(c, audit.MachineDaemonRestart).
			Str("machine_id", monoflake.ID(m.MachineID).String()).
			Msg("agentrqd restart requested")
		h.crud.RecordMachineCommand(ctx, entity.RecordMachineCommandRequest{
			UserID:    signedin.AccountID(c),
			MachineID: m.MachineID,
			Action:    entity.ActionMachineRestart,
		})

		c.Status(http.StatusAccepted)
		return nil
	}
}

// updateDaemon sends the update a machine offered, to exactly that version.
func (h *handler) updateDaemon(c fiber.Ctx, version string) error {
	ctx, cancel := newContext(c)
	defer cancel()

	approved, err := h.crud.ApproveMachineUpdate(ctx, entity.ApproveMachineUpdateRequest{
		UserID:    signedin.AccountID(c),
		MachineID: c.Params("id"),
		Version:   version,
	})
	if err != nil {
		if errors.Is(err, _crud.ErrNoUpdateOffered) {
			c.Status(http.StatusConflict)
			return c.Send(mapper.FromMessageToHTTPResponse(err.Error(), http.StatusConflict))
		}
		e, status := mapper.FromErrorToHTTPResponse(err)
		c.Status(status)
		return c.Send(e)
	}

	if !h.commandMachine(c, approved.MachineID, approved.RunningVersion, wire.CapabilityUpdate,
		wire.OpUpdateNow, wire.UpdateNow{Version: approved.Version}) {
		return nil
	}

	// Audited, because this destroys work that somebody else may be in the
	// middle of. Who approved it, for which machine, to which version.
	auditOK(c, audit.MachineDaemonUpdate).
		Str("machine_id", monoflake.ID(approved.MachineID).String()).
		Str("version", approved.Version).
		Msg("agentrqd update approved")
	h.crud.RecordMachineCommand(ctx, entity.RecordMachineCommandRequest{
		UserID:    signedin.AccountID(c),
		MachineID: approved.MachineID,
		Action:    entity.ActionMachineUpdate,
	})

	c.Status(http.StatusAccepted)
	return nil
}

// commandMachine sends a restart or an update to a machine's daemon, and
// reports whether it did; when it did not, it has answered the request.
//
// Only to a daemon that is at least wire.MinRemoteControlVersion and says the
// capability. An older one ignores the op, or worse: its update never came
// back under a service manager, and the agents it restored had no rows.
func (h *handler) commandMachine(c fiber.Ctx, machineID int64, version, capability string, op wire.Op, body any) bool {
	refuse := func(status int, message string) bool {
		c.Status(status)
		_ = c.Send(mapper.FromMessageToHTTPResponse(message, status))
		return false
	}
	if h.machineRegistry == nil {
		return refuse(http.StatusServiceUnavailable, "machine connections are not available on this server")
	}
	if _, err := h.machineRegistry.Get(machineID); err != nil {
		return refuse(http.StatusConflict, "that machine is not connected")
	}
	if !wire.VersionAtLeast(version, wire.MinRemoteControlVersion) || !h.machineRegistry.HasCapability(machineID, capability) {
		return refuse(http.StatusConflict,
			"update agentrqd on this machine by hand to "+wire.MinRemoteControlVersion+" or newer to restart or update it from here")
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return refuse(http.StatusInternalServerError, err.Error())
	}
	frame, err := wire.ControlFrame(wire.Control{Op: op, Body: raw})
	if err != nil {
		return refuse(http.StatusInternalServerError, err.Error())
	}
	if err := h.machineRegistry.Send(machineID, frame); err != nil {
		zlog.Error().Err(err).Int64("machine_id", machineID).Str("op", string(op)).Msg("[machine] could not send a command")
		return refuse(http.StatusBadGateway, "could not reach that machine")
	}
	return true
}

func (h *handler) listMachines() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.ListMachines(ctx, entity.ListMachinesRequest{
			UserID: signedin.AccountID(c),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.JSON(rs)
	}
}

func (h *handler) getMachine() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.GetMachine(ctx, entity.GetMachineRequest{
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

// updateMachine renames a machine or flips its kill switch.
func (h *handler) updateMachine() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)

		// Pointers, so "not mentioned" and "set to empty/false" stay different
		// requests. Without that, a rename would silently re-enable a machine
		// somebody had deliberately turned off.
		// maxSessions stays raw because null means something here: back to
		// the server's cap, which a nil pointer could not tell from absent.
		var payload struct {
			Name        *string         `json:"name"`
			Enabled     *bool           `json:"enabled"`
			MaxSessions json.RawMessage `json:"maxSessions"`
		}
		if err := c.Bind().Body(&payload); err != nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		var maxSessions *int
		if len(payload.MaxSessions) > 0 {
			if err := json.Unmarshal(payload.MaxSessions, &maxSessions); err != nil {
				c.Status(http.StatusUnprocessableEntity)
				return c.Send(_invalidPayload)
			}
		}

		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.UpdateMachine(ctx, entity.UpdateMachineRequest{
			UserID:         signedin.AccountID(c),
			MachineID:      c.Params("id"),
			Name:           payload.Name,
			Enabled:        payload.Enabled,
			SetMaxSessions: len(payload.MaxSessions) > 0,
			MaxSessions:    maxSessions,
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Disabling is a kill switch, and a kill switch that waits for the
		// other end to cooperate is not one. The database change alone would
		// leave a connected daemon running until it next authenticated, so the
		// socket is closed from this side now.
		if payload.Enabled != nil && !*payload.Enabled {
			h.dropMachineSocket(rs.Machine.ID)
		} else if len(payload.MaxSessions) > 0 {
			h.sendSessionLimit(ctx, signedin.AccountID(c), rs.Machine.ID)
		}
		return c.JSON(rs)
	}
}

func (h *handler) deleteMachine() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()

		id := c.Params("id")
		if err := h.crud.DeleteMachine(ctx, entity.DeleteMachineRequest{
			UserID:    signedin.AccountID(c),
			MachineID: id,
		}); err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		// Same reasoning as disabling: the row going is what makes the token
		// unusable, but a daemon already connected would keep running until it
		// next tried to authenticate.
		h.dropMachineSocket(id)
		auditOK(c, audit.MachineDelete).Str("machine_id", id).Msg("machine removed")

		c.Status(http.StatusNoContent)
		return nil
	}
}

// confirmMachine lets a held machine in again. The account's own person alone:
// anybody else's yes is what the hold is there to keep out.
func (h *handler) confirmMachine() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		if signedin.PersonID(c) != signedin.AccountID(c) {
			return c.Status(fiber.StatusForbidden).Send(mapper.FromMessageToHTTPResponse("Only the account's own person can confirm a machine.", fiber.StatusForbidden))
		}
		var payload struct {
			ConnectedFrom string `json:"connectedFrom"`
		}
		if err := c.Bind().Body(&payload); err != nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()

		if err := h.crud.ConfirmMachine(ctx, entity.ConfirmMachineRequest{
			UserID: signedin.AccountID(c), MachineID: c.Params("id"), ConnectedFrom: payload.ConnectedFrom,
		}); err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.SendStatus(http.StatusNoContent)
	}
}

// sendSessionLimit tells a machine's daemon its new limit now, when this
// instance holds its socket. The next heartbeat is the guarantee: it reports
// the limit the daemon has, and a stale one is sent again.
func (h *handler) sendSessionLimit(ctx context.Context, userID, machineID string) {
	mid := monoflake.IDFromBase62(machineID).Int64()
	res, err := h.crud.MachineSessionLimit(ctx, entity.MachineSessionLimitRequest{
		MachineID: mid, UserID: monoflake.IDFromBase62(userID).Int64(),
	})
	if err != nil {
		zlog.Warn().Err(err).Str("machine", machineID).Msg("[machine] could not read the new session limit; the next heartbeat sends it")
		return
	}
	if err := machinectrl.SendSessionLimit(h.machineRegistry, mid, res.Limit); err != nil {
		zlog.Debug().Err(err).Str("machine", machineID).Msg("[machine] the daemon is not connected here; the next heartbeat sends its limit")
	}
}

// dropMachineSocket closes a machine's socket if this instance holds it.
//
// Only this instance's — another one holding the socket will not be reached
// here. That is a known limit of revoking across instances and is why a
// disabled machine is also refused at the next authentication: the socket
// closing is the fast path, not the guarantee.
func (h *handler) dropMachineSocket(machineID string) {
	if h.machineRegistry == nil {
		return
	}
	if id := monoflake.IDFromBase62(machineID).Int64(); id != 0 {
		h.machineRegistry.Drop(id)
	}
}

// createEnrolmentCode hands out a short code to type on a machine.
func (h *handler) createEnrolmentCode() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		// A code connects a machine under the account alone.
		if onAnotherAccount(c) {
			return refuseOtherAccount(c)
		}

		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.CreateEnrolmentCode(ctx, entity.CreateEnrolmentCodeRequest{
			UserID: signedin.AccountID(c),
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		auditOK(c, audit.MachineEnrolmentCodeCreate).Msg("machine enrolment code created")
		// The code is in this response and nowhere else — only its hash is
		// stored, so this is the single moment it can be shown.
		c.Status(http.StatusCreated)
		return c.JSON(rs)
	}
}

// enrolMachine trades a code for a machine identity.
func (h *handler) enrolMachine() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)

		rq := mapper.FromHTTPRequestToEnrolMachineRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}

		ctx, cancel := newContext(c)
		defer cancel()

		rs, err := h.crud.EnrolMachine(ctx, *rq)
		if err != nil {
			if errors.Is(err, _crud.ErrEnrolmentRejected) {
				// One answer for every reason. "Unknown", "expired" and
				// "already used" are different facts, and telling them apart
				// lets someone holding a stolen code learn whether it was ever
				// real. The person who just typed it fetches a new code in all
				// three cases.
				auditFailedAs(c, audit.MachineEnrol, audit.ActorMachine, "code_rejected").Msg("machine enrolment refused")
				c.Status(http.StatusUnauthorized)
				return c.Send(mapper.FromMessageToHTTPResponse(
					"enrolment code rejected — fetch a new one from Machines → Add machine",
					http.StatusUnauthorized))
			}
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}

		auditAs(c, audit.MachineEnrol, audit.ActorMachine).Str("user_id", rs.UserID).
			Str("machine_id", rs.MachineID).Msg("machine enrolled")
		c.Status(http.StatusCreated)
		return c.JSON(rs)
	}
}
