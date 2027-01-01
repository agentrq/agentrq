// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"errors"
	"strings"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"
)

// _auditReasonGiven says on a config change's audit line whether the admin gave
// a reason for it. The reason itself is their own words, which the trail never
// holds.
const _auditReasonGiven = "reason_given"

func reasonGiven(reason string) bool { return strings.TrimSpace(reason) != "" }

// registerAdminConfigRoutes adds the stored config, one block per yaml
// namespace. A saved block takes effect when the server next starts.
func (h *handler) registerAdminConfigRoutes(r fiber.Router) {
	if h.license != nil {
		r.Get("/license", h.getLicense())
	}
	if h.appConfig == nil {
		return
	}
	r.Get("/configurations", h.listAppConfigurations())
	r.Put("/configurations/:key", h.updateAppConfiguration())
	r.Get("/configuration-histories", h.listAppConfigurationHistories())
	r.Post("/configuration-histories/:version/rollback", h.rollbackAppConfiguration())
	if h.loginIcons != nil {
		r.Post("/login-icons", h.uploadLoginIcon())
	}
}

// uploadLoginIcon takes a sign-in provider's icon as the request body and
// answers with its public link, for the provider's iconUrl.
func (h *handler) uploadLoginIcon() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToUploadLoginIconRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.loginIcons.Upload(ctx, *rq)
		if err != nil {
			return appConfigError(c, err)
		}
		auditAdmin(c, audit.AdminLoginIconUpload).Msg("login icon uploaded")
		c.Set(_headerContentType, _mimeJSON)
		return c.Status(fiber.StatusCreated).Send(mapper.FromUploadLoginIconResponseEntityToHTTPResponse(rs))
	}
}

// getLicense is the edition and how its key stands now, which the setup
// step and the config page show.
func (h *handler) getLicense() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		st := h.license.State(ctx)
		// Counted now: the admin looks right after removing an account. One
		// that cannot be counted still leaves the key to be seen and saved.
		seats, err := h.crud.LicenseSeats(ctx, true)
		if err != nil {
			zlog.Warn().Err(err).Msg("[license] failed to count the accounts")
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromLicenseStateToHTTPResponse(st, seats))
	}
}

func (h *handler) listAppConfigurations() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		blocks, err := h.appConfig.List(ctx)
		if err != nil {
			return appConfigError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromAppConfigurationEntitiesToHTTPResponse(blocks))
	}
}

func (h *handler) updateAppConfiguration() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToUpdateAppConfigurationRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		block, err := h.appConfig.Update(ctx, *rq)
		if err != nil {
			return appConfigError(c, err)
		}
		// Its secrets masked: the controller shows only whether one is set.
		e := auditAdmin(c, audit.AdminConfigUpdate).Str("key", rq.Key).Bool(_auditReasonGiven, reasonGiven(rq.Reason))
		if len(block.Changes) > 0 {
			e = e.RawJSON("changes", block.Changes)
		}
		e.Msg("configuration changed")
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromAppConfigurationEntityToHTTPResponse(block))
	}
}

func (h *handler) listAppConfigurationHistories() fiber.Handler {
	return func(c fiber.Ctx) error {
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.appConfig.Histories(ctx)
		if err != nil {
			return appConfigError(c, err)
		}
		c.Set(_headerContentType, _mimeJSON)
		return c.Send(mapper.FromAppConfigurationHistoriesEntityToHTTPResponse(rs))
	}
}

func (h *handler) rollbackAppConfiguration() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToRollbackAppConfigurationRequestEntity(c)
		if rq == nil {
			return c.Status(fiber.StatusBadRequest).Send(_invalidPayload)
		}
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.appConfig.Rollback(ctx, *rq)
		if err != nil {
			return appConfigError(c, err)
		}
		auditAdmin(c, audit.AdminConfigRollback).Int64("version", rq.Version).Bool(_auditReasonGiven, reasonGiven(rq.Reason)).RawJSON("changes", rs.Changes).Msg("configuration rolled back")
		return c.SendStatus(fiber.StatusNoContent)
	}
}

// appConfigError answers a refused block with its reason, which names the
// setting at fault, and anything else as the generic error.
func appConfigError(c fiber.Ctx, err error) error {
	c.Set(_headerContentType, _mimeJSON)
	var refused *entity.AppConfigurationError
	if errors.As(err, &refused) {
		return c.Status(fiber.StatusUnprocessableEntity).Send(mapper.FromMessageToHTTPResponse(refused.Message, fiber.StatusUnprocessableEntity))
	}
	zlog.Error().Err(err).Msg("admin config")
	e, status := mapper.FromErrorToHTTPResponse(err)
	return c.Status(status).Send(e)
}
