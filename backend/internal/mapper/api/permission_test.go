// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

func TestFromHTTPRequestToSendPermissionVerdictRequestEntity(t *testing.T) {
	card := monoflake.ID(77).String()
	for body, want := range map[string]*entity.PermissionVerdict{
		`{"messageId":"` + card + `","requestId":"r","behavior":"deny","decidedBy":"guardrail"}`: {
			TaskID: 42, CardID: 77, RequestID: "r", Behavior: "deny", DecidedBy: "guardrail"},
		`{"requestId":"r","behavior":"allow"}`:                 {TaskID: 42, RequestID: "r", Behavior: "allow"},
		`{"messageId":"?","requestId":"r","behavior":"allow"}`: nil,
		`{`: nil,
	} {
		var got *entity.PermissionVerdict
		app := fiber.New()
		app.Post("/tasks/:taskID/permission", func(c fiber.Ctx) error {
			got = FromHTTPRequestToSendPermissionVerdictRequestEntity(c)
			return nil
		})
		req := httptest.NewRequest(http.MethodPost, "/tasks/"+monoflake.ID(42).String()+"/permission", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if _, err := app.Test(req); err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: got %+v, want %+v", body, got, want)
		}
	}
}
