// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// The sign-in and sign-up pages learn, before anybody signs in, that there are
// no new accounts, and where to go instead.
func TestAuthConfig_SaysThatSignUpsAreOff(t *testing.T) {
	for _, want := range []Params{{}, {SignUpsOff: true}, {SignUpsOff: true, SignUpURL: "https://app.example.com"}} {
		app := fiber.New()
		if _, err := New(Params{Router: app.Group(_routeBasePath), SignUpsOff: want.SignUpsOff, SignUpURL: want.SignUpURL}); err != nil {
			t.Fatal(err)
		}
		resp, err := app.Test(httptest.NewRequest("GET", _routeBasePath+"/auth/config", nil))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			SignUpsOff *bool
			SignUpURL  *string
		}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.SignUpsOff == nil || got.SignUpURL == nil || *got.SignUpsOff != want.SignUpsOff || *got.SignUpURL != want.SignUpURL {
			t.Errorf("got %v and %v, want %v and %q", got.SignUpsOff, got.SignUpURL, want.SignUpsOff, want.SignUpURL)
		}
	}
}
