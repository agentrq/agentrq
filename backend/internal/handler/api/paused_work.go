// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// errSharedUnknown is an add-on that did not say who works in the account.
const errSharedUnknown err = "could not check who works in this account: try again"

// sharedAccount reports whether several people work in the signed-in person's
// account: always on somebody else's, and on their own when the add-on that
// signs people in says so.
func (h *handler) sharedAccount(c fiber.Ctx, ctx context.Context) (bool, error) {
	if onAnotherAccount(c) {
		return true, nil
	}
	if h.addOnAuthn == nil || h.addOnAuthn.Shared == nil {
		return false, nil
	}
	return auth.AskAddOn(ctx, addOnAdminWait, func(ctx context.Context) (bool, error) {
		return h.addOnAuthn.Shared(ctx, monoflake.IDFromBase62(signedin.AccountID(c)).Int64())
	})
}

func (h *handler) listPausedWork() fiber.Handler {
	return h.forAccountAdmin(func(c fiber.Ctx, ctx context.Context) error {
		shared, err := h.sharedAccount(c, ctx)
		if err != nil {
			return c.Status(http.StatusServiceUnavailable).Send(mapper.FromMessageToHTTPResponse(errSharedUnknown.Error(), http.StatusServiceUnavailable))
		}
		rs, err := h.crud.ListPausedWork(ctx, entity.ListPausedWorkRequest{UserID: signedin.AccountID(c), Shared: shared})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		return c.Send(mapper.FromListPausedWorkResponseEntityToHTTPResponse(rs))
	})
}

func (h *handler) startPausedWork() fiber.Handler {
	return h.forAccountAdmin(func(c fiber.Ctx, ctx context.Context) error {
		rq := mapper.FromHTTPRequestToStartPausedWorkRequestEntity(c)
		if rq == nil || len(rq.TriggerIDs)+len(rq.StepIDs) > maxStartPaused {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}
		rq.UserID, rq.PersonID = signedin.AccountID(c), signedin.PersonID(c)
		rs, err := h.crud.StartPausedWork(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		return c.Send(mapper.FromStartPausedWorkResponseEntityToHTTPResponse(rs))
	})
}
