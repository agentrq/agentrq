// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

type accountNamer struct {
	crud.Controller
	name int64
}

func (a accountNamer) AccountName(int64) string { return monoflake.ID(a.name).String() }

// Root's id is every server's, so only the one it had before a move names
// its cache; with none, it has no cache.
func TestTheSignedInUsersCacheKey(t *testing.T) {
	const former = int64(482467435371298817)
	for _, tc := range []struct {
		about      string
		user, name int64
		want       any
	}{
		{"a moved root", rootaccount.ID, former, monoflake.ID(former).String()},
		{"a new server's root", rootaccount.ID, rootaccount.ID, ""},
		{"anyone else", 42, 42, nil},
	} {
		h := &handler{crud: accountNamer{name: tc.name}}
		app := fiber.New()
		app.Get("/auth/user", func(c fiber.Ctx) error {
			signedin.Set(c, monoflake.ID(tc.user).String(), monoflake.ID(tc.user).String())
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
