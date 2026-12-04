// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// Browsers drop tabs and newlines from a Location before following it, so
// "/\t/evil.com" is followed as "//evil.com": another site.
func TestSanitizeRedirectURLRefusesSlashesSplitByWhitespace(t *testing.T) {
	h := &handler{baseURL: "http://localhost:3000"}
	for _, in := range []string{"/\t/evil.com", "/\n/evil.com", "/\r\n/evil.com", "/\t\\evil.com"} {
		if got := h.sanitizeRedirectURL(in); got != "/" {
			t.Errorf("sanitizeRedirectURL(%q) = %q, want \"/\"", in, got)
		}
	}
}

// The same through Fiber, as a sign-in callback sends it: the Location a
// browser follows carries no tab.
func TestRedirectLocationCarriesNoWhitespaceSplitSlashes(t *testing.T) {
	h := &handler{baseURL: "http://localhost:3000"}
	app := fiber.New()
	app.Get("/cb", func(c fiber.Ctx) error {
		return c.Redirect().Status(fiber.StatusFound).To(h.sanitizeRedirectURL(c.Query("redirect_url")))
	})
	resp, err := app.Test(httptest.NewRequest("GET", "/cb?redirect_url="+url.QueryEscape("/\t/evil.com"), nil))
	if err != nil {
		t.Fatal(err)
	}
	loc := resp.Header.Get("Location")
	if strings.ContainsAny(loc, "\t\r\n") {
		t.Errorf("Location = %q; a browser drops the whitespace and follows it to //evil.com", loc)
	}
}
