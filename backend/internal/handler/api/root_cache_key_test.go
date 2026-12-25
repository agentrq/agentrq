// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

type accountNamer struct {
	crud.Controller
	name string
	err  error
}

func (a accountNamer) AccountName(_ context.Context, userID int64) (string, error) {
	if userID != rootaccount.ID {
		return "", errors.New("asked for another account")
	}
	return a.name, a.err
}

// Root's id is every server's, so its answer names its cache; one that
// cannot be named is empty, never left to the id.
func TestTheSignedInUsersCacheKey(t *testing.T) {
	for _, tc := range []struct {
		about string
		user  int64
		crud  accountNamer
		want  any
	}{
		{"root", rootaccount.ID, accountNamer{name: "made"}, "made"},
		{"root, unread", rootaccount.ID, accountNamer{err: errors.New("no database")}, ""},
		{"anyone else", 42, accountNamer{}, nil},
	} {
		h := &handler{crud: tc.crud}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			c.Locals("user_id", monoflake.ID(tc.user).String())
			return h.getAuthenticatedUser()(c)
		})
		status, raw := hookRequest(t, app, http.MethodGet, "/auth/user", nil, nil)
		body := map[string]any{}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusOK || body["cacheKey"] != tc.want {
			t.Errorf("%s: %d, cacheKey %v, want %v", tc.about, status, body["cacheKey"], tc.want)
		}
	}
}
