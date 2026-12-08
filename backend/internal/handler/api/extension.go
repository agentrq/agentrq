// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"

	"github.com/gofiber/fiber/v3"
)

// Extension is what an edition adds to the API. Empty, it adds nothing.
type Extension struct {
	// Routes registers routes on the signed-in /api/v1 router.
	Routes func(r fiber.Router)
	// EventIssues is what an event's tasks add as its issues; nil adds none.
	EventIssues func(ctx context.Context, userID, eventID int64) (any, error)
}

// NewContext is a request's context, with its deadline and its MCP claims.
func NewContext(c fiber.Ctx) (context.Context, context.CancelFunc) { return newContext(c) }

// SessionUser is the signed-in account.
func SessionUser(c fiber.Ctx) int64 { return sessionUser(c) }

// TeamErrorBody is the body and status a refused team request is answered
// with.
func TeamErrorBody(err error) ([]byte, int) { return teamErrorBody(err) }
