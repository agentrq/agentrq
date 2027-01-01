// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// In cluster mode a request from outside has no account to be sent on by, so
// any instance answers an add-on's public route, with no stamp on it.
func TestClusterModeAnswersAPublicRouteWithNoAccount(t *testing.T) {
	withAddOns(t, addon.AddOn{Name: "outside", Block: "outside", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{PublicRoutes: func(r fiber.Router) {
			r.Post("/events", func(c fiber.Ctx) error { return c.SendString("taken") })
		}}, nil
	}})
	a := newTestApp(t, clusterOn(t, "127.0.0.1:0"), func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"outside": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	})

	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/v1/public/addons/outside/events", nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Real-IP", "203.0.113.5")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "taken" {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}
