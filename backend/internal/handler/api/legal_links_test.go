// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// The sign-in page is told the addresses of the operator's terms and privacy
// policy, and "" for each that is not set.
func TestAuthConfig_NamesTheTerms(t *testing.T) {
	for _, want := range [][2]string{{"", ""}, {"https://example.com/terms", "https://example.com/privacy"}} {
		app := fiber.New()
		if _, err := New(Params{Router: app.Group(_routeBasePath), TermsURL: want[0], PrivacyURL: want[1]}); err != nil {
			t.Fatal(err)
		}
		resp, err := app.Test(httptest.NewRequest("GET", _routeBasePath+"/auth/config", nil))
		if err != nil {
			t.Fatal(err)
		}
		var got struct{ TermsURL, PrivacyURL *string }
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.TermsURL == nil || got.PrivacyURL == nil || [2]string{*got.TermsURL, *got.PrivacyURL} != want {
			t.Errorf("got %v and %v, want %q", got.TermsURL, got.PrivacyURL, want)
		}
	}
}
