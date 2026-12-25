// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/service/hosts"
	"github.com/gofiber/fiber/v3"
)

// crossSite reports whether a request came from another site's page. The
// deployment's own origins never do, even where a proxy rewrote the Host.
func crossSite(d hosts.Deployment) func(fiber.Ctx) bool {
	p := http.NewCrossOriginProtection()
	for _, origin := range d.AppOrigins() {
		// One that is not an origin matches no request.
		_ = p.AddTrustedOrigin(origin)
	}
	return func(c fiber.Ctx) bool {
		r := &http.Request{Method: c.Method(), Host: c.Host(), Header: http.Header{}}
		// Browsers send Sec-Fetch-Site to HTTPS and localhost only, Origin always.
		for _, name := range []string{"Sec-Fetch-Site", "Origin"} {
			r.Header.Set(name, c.Get(name))
		}
		return p.Check(r) != nil
	}
}
