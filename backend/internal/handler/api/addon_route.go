// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// What an add-on's route is given of the server's own routes, through its
// addon.Host.

// RequestContext is the context a request runs in, as the server's own
// routes make it: the request's deadline, the signed-in caller and its
// audit client.
func RequestContext(c fiber.Ctx) (context.Context, context.CancelFunc) {
	return newContext(c)
}

// AuditOK starts the audit line of an action the signed-in person took, or, on
// an admin route, the admin.
func AuditOK(c fiber.Ctx, a audit.Action) *zerolog.Event {
	return auditAs(c, a, auditClient(c).Actor)
}

// AuditRefused starts the audit line of an action the person, or the admin,
// was refused, for reason; nil past the client's limit of refusal lines.
func AuditRefused(c fiber.Ctx, a audit.Action, reason string) *zerolog.Event {
	return auditFailedAs(c, a, auditClient(c).Actor, reason)
}

// SendFile answers with a file as a task's attachment is answered:
// sandboxed, with its name.
func SendFile(c fiber.Ctx, mimeType, filename string, data []byte) error {
	c.Set(fiber.HeaderContentDisposition, contentDisposition(sandboxFile(c, storage.FileType(mimeType, filename)), filename))
	return sendRange(c, data)
}

// TaskOfferer offers a task a person just made to its workspace's agent, as
// the REST API's create route does: the handler New returns is one.
type TaskOfferer interface {
	OfferTask(ctx context.Context, userID string, t entity.Task)
}

// OfferTask offers t, which userID just made, to its workspace's agent when
// it is assigned to it and the agent has room.
func (h *handler) OfferTask(ctx context.Context, userID string, t entity.Task) {
	h.offerHumanTask(ctx, userID, t)
}
