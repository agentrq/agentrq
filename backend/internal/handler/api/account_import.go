// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/accountimport"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// importWait bounds an import's request: the upload, its turn, the check, and
// its way to the file store.
func importWait() time.Duration {
	return uploadWait() + 3*time.Minute + accountimport.StoreWithin()
}

// importAccountData takes the body, the .json.gz file Export my data
// downloads, and checks it: 200 with what it would bring in, leave as it is
// and leave out, for the person to approve. With ?confirm=true, which they
// send once they have, it is checked again and queued: 202. With ?text=n it
// answers one text of the file that the check's answer had no room for.
func (h *handler) importAccountData() fiber.Handler {
	return func(c fiber.Ctx) error {
		return h.upload(c, *mapper.FromHTTPRequestToAccountImportUploadRequestEntity(c))
	}
}

// upload takes the body, the file rq is about, from the signed-in person.
func (h *handler) upload(c fiber.Ctx, rq entity.AccountImportUpload) error {
	c.Set(_headerContentType, _mimeJSON)
	held := h.uploads.take(c)
	rq.UserID, rq.PersonID = monoflake.IDFromBase62(signedin.AccountID(c)).Int64(), monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
	rq.File, rq.Size = held.body, held.size
	ctx, cancel := newContext(c)
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, importWait())
	defer stop()
	if at, ok := mapper.FromHTTPRequestToAccountImportTextAt(c); ok {
		text, err := h.imports.Text(ctx, rq, at)
		if err != nil {
			e, status := mapper.FromErrorToHTTPResponse(err)
			return c.Status(status).Send(e)
		}
		return c.Send(mapper.FromAccountImportTextToHTTPResponse(text))
	}
	job, err := h.imports.Upload(ctx, rq)
	if err != nil {
		e, status := mapper.FromErrorToHTTPResponse(err)
		if status == http.StatusInternalServerError {
			zlog.Error().Err(err).Msg("failed to take an account import")
		}
		return c.Status(status).Send(e)
	}
	if job.Status == entity.AccountImportQueued {
		c.Status(http.StatusAccepted)
	}
	return c.Send(mapper.FromAccountImportJobEntityToHTTPResponse(&job))
}

// getAccountImport answers the account's newest import, null without one.
func (h *handler) getAccountImport() fiber.Handler {
	return func(c fiber.Ctx) error { return h.lastImport(c, entity.DataFileRequest{Kind: addon.AccountFileKind}) }
}

// lastImport answers the newest import of the file rq is about.
func (h *handler) lastImport(c fiber.Ctx, rq entity.DataFileRequest) error {
	c.Set(_headerContentType, _mimeJSON)
	ctx, cancel := newContext(c)
	defer cancel()
	rq.UserID, rq.PersonID = monoflake.IDFromBase62(signedin.AccountID(c)).Int64(), monoflake.IDFromBase62(signedin.PersonID(c)).Int64()
	job, err := h.imports.Last(ctx, rq)
	return sendImport(c, job, err)
}

// stopAccountImportFiles fetches no more files for the account's imports, and
// answers the newest.
func (h *handler) stopAccountImportFiles() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		job, err := h.imports.StopFiles(ctx, monoflake.IDFromBase62(signedin.AccountID(c)).Int64(), monoflake.IDFromBase62(signedin.PersonID(c)).Int64())
		return sendImport(c, job, err)
	}
}

// sendImport answers an import, or null where err says there is none.
func sendImport(c fiber.Ctx, job entity.AccountImportJob, err error) error {
	if errors.Is(err, entity.ErrNotFound) {
		return c.Send(mapper.FromAccountImportJobEntityToHTTPResponse(nil))
	}
	if err != nil {
		e, status := mapper.FromErrorToHTTPResponse(err)
		return c.Status(status).Send(e)
	}
	return c.Send(mapper.FromAccountImportJobEntityToHTTPResponse(&job))
}
