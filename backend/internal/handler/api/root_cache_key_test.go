// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

type accountNamer struct{ crud.Controller }

func (accountNamer) AccountName(userID int64) string {
	return "account " + monoflake.ID(userID).String()
}

// Root's id is every server's, so its answer names its cache.
func TestTheSignedInUsersCacheKey(t *testing.T) {
	for user, want := range map[int64]any{rootaccount.ID: "account 00000000001", 42: nil} {
		h := &handler{crud: accountNamer{}}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			c.Locals("user_id", monoflake.ID(user).String())
			return h.getAuthenticatedUser()(c)
		})
		status, raw := hookRequest(t, app, http.MethodGet, "/auth/user", nil, nil)
		body := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusOK || body["cacheKey"] != want {
			t.Errorf("account %d: %d, cacheKey %v, want %v", user, status, body["cacheKey"], want)
		}
	}
}
