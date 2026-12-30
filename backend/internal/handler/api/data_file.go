// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerDataFileRoutes serves the add-ons' own kinds of files, as
// registerAccountRoutes does an account's: each add-on says who may.
func (h *handler) registerDataFileRoutes() {
	r := h.router.Group("/data/:kind")
	r.Get("/export", h.exportDataFile()).Name("data_file:export")
	// Who may not take data away may not bring any in either.
	r.Post("/import", h.alsoAsks("data_file:export"), h.importDataFile()).Name("data_file:import")
	r.Get("/import", h.getDataFileImport()).Name("data_file_import:read")
}

func (h *handler) exportDataFile() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDataFileRequestEntity(c)
		if rq == nil {
			return fiber.ErrBadRequest
		}
		rq.UserID, rq.PersonID = monoflake.IDFromBase62(signedin.AccountID(c)).Int64(), monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
		ctx, cancel := newContext(c)
		defer cancel()
		return h.sendExport(ctx, c, exportAudit{start: audit.AccountDataFileExportStart, end: audit.AccountDataFileExport, kind: rq.Kind, of: rq.Of}, func(ctx context.Context, file *exportFile) (exported, error) {
			rs, err := h.crud.ExportDataFile(ctx, *rq, mapper.NewDataFileWriter(file))
			if err != nil {
				return exported{}, err
			}
			x := exported{name: "agentrq-" + rq.Kind + "-" + rs.ExportedAt.Format("2006-01-02")}
			if len(rs.Notes) > 0 {
				x.notes = mapper.FromDataNotesToHeader(rs.Notes)
			}
			return x, nil
		})
	}
}

// importDataFile is importAccountData of an add-on's file.
func (h *handler) importDataFile() fiber.Handler {
	return func(c fiber.Ctx) error {
		of := mapper.FromHTTPRequestToDataFileRequestEntity(c)
		if of == nil {
			return fiber.ErrBadRequest
		}
		rq := mapper.FromHTTPRequestToAccountImportUploadRequestEntity(c)
		rq.Kind, rq.Of = of.Kind, of.Of
		return h.upload(c, *rq)
	}
}

func (h *handler) getDataFileImport() fiber.Handler {
	return func(c fiber.Ctx) error {
		rq := mapper.FromHTTPRequestToDataFileRequestEntity(c)
		if rq == nil {
			return fiber.ErrBadRequest
		}
		return h.lastImport(c, *rq)
	}
}
