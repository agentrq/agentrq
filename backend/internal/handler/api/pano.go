// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// registerPanoRoutes serves the account's Pano under /pano. The person
// writes as workspace 0; agents write through the pano MCP tool.
func (h *handler) registerPanoRoutes() {
	r := h.router.Group("/pano")
	r.Get("", h.listPanoDocs()).Name("pano:list")
	r.Post("", h.withFiles, h.savePanoDoc()).Name("pano:create")
	r.Get("/:id", h.getPanoDoc()).Name("pano:read")
	r.Put("/:id", h.withFiles, h.savePanoDoc()).Name("pano:update")
	r.Delete("/:id", h.deletePanoDoc()).Name("pano:delete")
	r.Post("/:id/comments", h.addPanoComment()).Name("pano_comment:create")
	r.Post("/:id/attachments", h.withFiles, h.attachPanoFiles()).Name("pano_attachment:create")
	r.Get("/:id/files/:fileId", h.getPanoFile()).Name("pano_file:read")
}

func sendPanoError(c fiber.Ctx, err error) error {
	e, status := mapper.FromErrorToHTTPResponse(err)
	c.Status(status)
	return c.Send(e)
}

func (h *handler) listPanoDocs() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.ListPanoDocs(ctx, entity.ListPanoDocsRequest{UserID: signedin.AccountID(c)})
		if err != nil {
			return sendPanoError(c, err)
		}
		return c.Send(mapper.FromListPanoDocsResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) getPanoDoc() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetPanoDocRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetPanoDoc(ctx, *rq)
		if err != nil {
			return sendPanoError(c, err)
		}
		return c.Send(mapper.FromPanoDocEntityToHTTPResponse(rs.Doc))
	}
}

// getPanoFile serves a file of the account's own doc, linked or attached,
// sandboxed as a task's attachment is.
func (h *handler) getPanoFile() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToGetPanoFileRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.GetPanoFile(ctx, *rq)
		if err != nil {
			return sendPanoError(c, err)
		}
		c.Set(fiber.HeaderContentDisposition, contentDisposition(sandboxFile(c, rs.MimeType), rs.Filename))
		return c.Send(rs.Data)
	}
}

// savePanoDoc creates a doc on POST /pano and replaces one on PUT /pano/:id.
func (h *handler) savePanoDoc() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToSavePanoDocRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.SavePanoDoc(ctx, *rq)
		if err != nil {
			return sendPanoError(c, err)
		}
		if rq.ID == 0 {
			c.Status(http.StatusCreated)
		}
		return c.Send(mapper.FromPanoDocEntityToHTTPResponse(rs.Doc))
	}
}

func (h *handler) deletePanoDoc() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToDeletePanoDocRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		if err := h.crud.DeletePanoDoc(ctx, *rq); err != nil {
			return sendPanoError(c, err)
		}
		c.Status(http.StatusNoContent)
		return c.Send([]byte(""))
	}
}

func (h *handler) addPanoComment() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToAddPanoCommentRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.AddPanoComment(ctx, *rq)
		if err != nil {
			return sendPanoError(c, err)
		}
		c.Status(http.StatusCreated)
		return c.Send(mapper.FromAddPanoCommentResponseEntityToHTTPResponse(rs))
	}
}

func (h *handler) attachPanoFiles() fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(_headerContentType, _mimeJSON)
		rq := mapper.FromHTTPRequestToAttachPanoFilesRequestEntity(c)
		if rq == nil {
			c.Status(http.StatusUnprocessableEntity)
			return c.Send(_invalidPayload)
		}
		rq.UserID = signedin.AccountID(c)

		ctx, cancel := newContext(c)
		defer cancel()
		rs, err := h.crud.AttachPanoFiles(ctx, *rq)
		if err != nil {
			return sendPanoError(c, err)
		}
		c.Status(http.StatusCreated)
		return c.Send(mapper.FromAttachPanoFilesResponseEntityToHTTPResponse(rs))
	}
}
