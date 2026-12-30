// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"compress/gzip"
	"context"
	"net/http"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerAccountRoutes serves what holds in every workspace of an account:
// its settings, its own presets, the download of all its data, the import of
// such a file and its deletion. The preset handlers are the workspace ones; with no :id in the
// path they work on the account's.
func (h *handler) registerAccountRoutes() {
	r := h.router.Group("/account")
	r.Get("/settings", h.getAccountSettings()).Name("account_settings:read")
	r.Put("/settings", h.updateAccountSettings()).Name("account_settings:update")
	r.Get("/presets", h.listWorkspacePresets()).Name("account_preset:list")
	r.Post("/presets", h.createWorkspacePreset()).Name("account_preset:create")
	r.Put("/presets/:name", h.updateWorkspacePreset()).Name("account_preset:update")
	r.Delete("/presets/:name", h.deleteWorkspacePreset()).Name("account_preset:delete")
	r.Get("/export", h.exportAccountData()).Name("account:export")
	// Whoever may not take the account's data away may not bring any in.
	r.Post("/import", h.alsoAsks("account:export"), h.importAccountData()).Name("account:import")
	r.Get("/import", h.getAccountImport()).Name("account_import:read")
	r.Delete("", h.deleteAccount()).Name("account:delete")
	r.Get("/paused-tasks", h.listPausedTasks()).Name("paused_task:list")
	r.Post("/paused-tasks/start", h.startPausedTasks()).Name("paused_task:start")
	r.Get("/paused-work", h.listPausedWork()).Name("paused_work:list")
	r.Post("/paused-work/start", h.startPausedWork()).Name("paused_work:start")
}

// deleteAccount deletes the signed-in person's account and signs them out;
// what it owns is deleted behind the answer. Its other sessions and its agents are refused by
// the token service from then on, and deletedaccounts closes what they hold
// open.
func (h *handler) deleteAccount() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeleteAccountRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.PersonID(c)
		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeleteAccount(ctx, *rq); err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		h.clearSession(c)
		return c.SendStatus(http.StatusNoContent)
	}
}

// _exportNotesHeader names what an import would not take of an exported file,
// for the page to say: the body is the file.
const _exportNotesHeader = "X-Agentrq-Export-Notes"

// exportAccountData answers everything the account worked on owns, which the
// middleware has checked the person may work on, as a gzipped JSON
// file to save, named for the day it was taken. The file itself is gzip, not
// the transfer: with Content-Encoding the browser would unpack it on the way.
func (h *handler) exportAccountData() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		email, _ := c.Locals("user_email").(string)
		name, _ := c.Locals("user_name").(string)
		ctx, cancel := newContext(c)
		defer cancel()
		// Whoever leaves gives up their place.
		ctx, stop := context.WithTimeout(ctx, _exportMost)
		defer stop()
		defer context.AfterFunc(h.uploads.asker(c), stop)()
		file, err := h.exports.hold(ctx, signedin.AccountID(c))
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		sent := false
		defer func() {
			if !sent {
				_ = file.Close()
			}
		}()
		zw := gzip.NewWriter(file)
		out := mapper.NewAccountExportWriter(zw)
		var tally accountimport.Tally
		rs, err := h.crud.ExportAccountData(ctx, entity.ExportAccountDataRequest{
			UserID: signedin.AccountID(c), PersonID: signedin.PersonID(c), Email: email, Name: name,
			OrganizationName: organizationWorkedOn(c),
		}, func(part *entity.AccountExport) error {
			tally.Add(part)
			return out.Write(part)
		})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		auditOK(c, audit.AccountExport).Msg("account data exported")
		_, _ = out.Close(), zw.Close() // into memory, which cannot fail
		if notes := append(rs.Notes, tally.TooLargeToImport(file.size, out.Size())...); len(notes) > 0 {
			c.Set(_exportNotesHeader, string(mapper.FromAccountExportNotesToHeader(notes)))
		}
		c.Set(_headerContentType, "application/gzip")
		c.Set(fiber.HeaderContentDisposition, contentDisposition("attachment", "agentrq-export-"+rs.ExportedAt.Format("2006-01-02")+".json.gz"))
		c.Set(fiber.HeaderCacheControl, "no-store")
		sent = true
		return c.SendStream(file, file.size)
	}
}

func (h *handler) getAccountSettings() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetAccountSettings(ctx, entity.GetAccountSettingsRequest{UserID: signedin.PersonID(c)})
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromAccountSettingsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) updateAccountSettings() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToUpdateAccountSettingsRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.PersonID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.UpdateAccountSettings(ctx, *rq)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			c.Status(status)
			return c.Send(e)
		}
		return c.Send(mapper.FromAccountSettingsResponseEntityToHTTPResponse(rs))
	}
}

// organizationWorkedOn is the name of the organization of the account worked
// on, where that is not the person's own and it has one; else "".
func organizationWorkedOn(c fiber.Ctx) string {
	if signedin.AccountID(c) == signedin.PersonID(c) {
		return ""
	}
	who, _ := c.Locals(_localIdentity).(auth.Identity)
	return who.OrganizationName
}
