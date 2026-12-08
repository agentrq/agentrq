// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// A secret request's token never reaches the access log; preflights are not
// logged at all.
func TestAccessLogRedactsTheToken(t *testing.T) {
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(zerolog.SyncWriter(&buf))
	t.Cleanup(func() { zlog.Logger = old })

	f := fiber.New()
	f.Use(accessLog())
	f.All("/*", func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusNoContent) })
	for _, req := range []struct{ method, path string }{
		{fiber.MethodGet, "/api/v1/secret-requests/TOKEN234XYZ"},
		{fiber.MethodPost, "/api/v1/secret-requests/TOKEN234XYZ/decline"},
		{fiber.MethodGet, "/secrets/request/TOKEN234XYZ"},
		{fiber.MethodOptions, "/api/v1/tasks"},
	} {
		if _, err := f.Test(httptest.NewRequest(req.method, req.path, nil)); err != nil {
			t.Fatal(err)
		}
	}
	logged := buf.String()
	if strings.Contains(logged, "TOKEN234XYZ") {
		t.Fatalf("the token was logged: %s", logged)
	}
	for _, want := range []string{`"path":"/api/v1/secret-requests/:token"`, `"path":"/api/v1/secret-requests/:token/decline"`, `"path":"/secrets/request/:token"`, `"method":"POST"`, `"status":204`} {
		if !strings.Contains(logged, want) {
			t.Errorf("the log lacks %s: %s", want, logged)
		}
	}
	if strings.Contains(logged, "/api/v1/tasks") {
		t.Errorf("a preflight was logged: %s", logged)
	}
}
