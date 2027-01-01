// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

const (
	// errNotAccountAdmin is a member who is not an admin of the account.
	errNotAccountAdmin err = "only an admin of this account can do this"
	// errAdminUnknown is an add-on that did not say; nobody is refused by it.
	errAdminUnknown err = "could not check whether you are an admin of this account: try again"
	// maxStartPaused is how many tasks one request may name.
	maxStartPaused = 500
	// addOnAdminWait bounds the question to the add-on.
	addOnAdminWait = 10 * time.Second
)

// accountAdmin is nil when the signed-in person is an admin of the account
// they work on: it is theirs, or the add-on that signs people in says so.
func (h *handler) accountAdmin(c fiber.Ctx, ctx context.Context) error {
	person, account := signedin.PersonID(c), signedin.AccountID(c)
	if person == account {
		return nil
	}
	if h.addOnAuthn == nil || h.addOnAuthn.Admin == nil {
		return errNotAccountAdmin
	}
	is, err := auth.AskAddOn(ctx, addOnAdminWait, func(ctx context.Context) (bool, error) {
		return h.addOnAuthn.Admin(ctx, monoflake.IDFromBase62(person).Int64(), monoflake.IDFromBase62(account).Int64())
	})
	if err != nil {
		return errAdminUnknown
	}
	if !is {
		return errNotAccountAdmin
	}
	return nil
}

// forAccountAdmin answers a request of somebody who is no admin of the account.
func (h *handler) forAccountAdmin(next func(c fiber.Ctx, ctx context.Context) error) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		switch err := h.accountAdmin(c, ctx); err {
		case nil:
			return next(c, ctx)
		case errNotAccountAdmin:
			return c.Status(http.StatusForbidden).Send(mapper.FromMessageToHTTPResponse(err.Error(), http.StatusForbidden))
		default:
			return c.Status(http.StatusServiceUnavailable).Send(mapper.FromMessageToHTTPResponse(err.Error(), http.StatusServiceUnavailable))
		}
	}
}

func (h *handler) listPausedTasks() fiber.Handler {
	return h.forAccountAdmin(func(c fiber.Ctx, ctx context.Context) error {
		rs, err := h.crud.ListPausedTasks(ctx, entity.ListPausedTasksRequest{UserID: signedin.AccountID(c)})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		return c.Send(mapper.FromListPausedTasksResponseEntityToHTTPResponse(rs))
	})
}

// startPausedTasks starts paused tasks again and offers each workspace's agent
// the first of its own: its queue has the others.
func (h *handler) startPausedTasks() fiber.Handler {
	return h.forAccountAdmin(func(c fiber.Ctx, ctx context.Context) error {
		rq := mapper.FromHTTPRequestToStartPausedTasksRequestEntity(c)
		if rq == nil || len(rq.TaskIDs) > maxStartPaused {
			return c.Status(http.StatusUnprocessableEntity).Send(_invalidPayload)
		}
		rq.UserID, rq.PersonID = signedin.AccountID(c), signedin.PersonID(c)
		rs, err := h.crud.StartPausedTasks(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		offered := map[int64]bool{}
		for _, t := range rs.Tasks {
			if t.Status == "notstarted" && !t.Held() && !offered[t.WorkspaceID] {
				offered[t.WorkspaceID] = true
				h.offerHumanTask(ctx, rq.UserID, t)
			}
		}
		return c.Send(mapper.FromStartPausedTasksResponseEntityToHTTPResponse(rs))
	})
}
