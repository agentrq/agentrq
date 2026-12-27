// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package signedin says who a signed-in request is from: the person, and the
// account whose things they work on. Today both are the same id.
package signedin

import "github.com/gofiber/fiber/v3"

// The keys are of a type of their own, so only this package reads or writes
// them.
type key int

const (
	personKey key = iota
	accountKey
)

// Set makes the request person's, working on account; both are base62 ids. An
// admin works on no account: "".
func Set(c fiber.Ctx, person, account string) {
	c.Locals(personKey, person)
	c.Locals(accountKey, account)
}

// PersonID is who is signed in, "" when nobody is. Only what belongs to the
// person goes by it: their settings, export, account deletion, push
// subscriptions, browser ticket, and who did something.
func PersonID(c fiber.Ctx) string {
	id, _ := c.Locals(personKey).(string)
	return id
}

// AccountID is the account whose things the person works on, "" when nobody is
// signed in. Everything that is not the person's goes by it.
func AccountID(c fiber.Ctx) string {
	id, _ := c.Locals(accountKey).(string)
	return id
}
