// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

func TestFromHTTPRequestToConnectSlackRequestEntity(t *testing.T) {
	ws := monoflake.ID(42).String()
	for _, tc := range []struct {
		name, id, body string
		want           *entity.ConnectSlackRequest
	}{
		{"whole", ws, `{"code":"c","state":"s"}`, &entity.ConnectSlackRequest{WorkspaceID: 42, Code: "c", State: "s"}},
		{"no code", ws, `{"state":"s"}`, nil},
		{"no state", ws, `{"code":"c"}`, nil},
		{"not JSON", ws, `{`, nil},
		{"no workspace", "0", `{"code":"c","state":"s"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got *entity.ConnectSlackRequest
			app := fiber.New()
			app.Post("/:id", func(c fiber.Ctx) error {
				got = FromHTTPRequestToConnectSlackRequestEntity(c)
				return nil
			})
			req := httptest.NewRequest("POST", "/"+tc.id, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if _, err := app.Test(req); err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
