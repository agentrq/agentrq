// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/gofiber/fiber/v3"
)

// fakeLicense answers State with st.
type fakeLicense struct {
	license.Service
	st license.State
}

func (f fakeLicense) State(context.Context) license.State { return f.st }

func adminLicenseApp(l license.Service) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", license: l}
	h.registerAdminRoutes(app)
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(time.Now().Add(time.Minute))}
}

func TestAdminLicense(t *testing.T) {
	ends := time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	for name, tc := range map[string]struct {
		st   license.State
		want string
	}{
		"not chosen yet": {license.State{Status: license.StatusUnset}, `{"edition":"","setupRequired":true,"status":"unset"}`},
		"a key that never ends": {
			license.State{Edition: license.Commercial, Status: license.StatusOK, Key: &license.Key{Type: "commercial", ServerName: "a.example"}},
			`{"edition":"commercial","setupRequired":false,"status":"ok","key":{"type":"commercial","serverName":"a.example","addons":[],"maxUsers":0,"maxRunningAgentsPerUser":0}}`,
		},
		"an expired key": {
			license.State{Edition: license.NonCommercial, Status: license.StatusExpired, Reason: "it ended", Key: &license.Key{
				Type: "polyform-noncommercial", ServerName: "a.example", Subject: "Acme", AddOns: []string{"webhook"},
				Limits: license.Limits{MaxUsers: 5, MaxRunningAgentsPerUser: 2}, ExpiresAt: ends,
			}},
			`{"edition":"polyform-noncommercial","setupRequired":false,"status":"expired","reason":"it ended","key":{"type":"polyform-noncommercial","serverName":"a.example","subject":"Acme","addons":["webhook"],"maxUsers":5,"maxRunningAgentsPerUser":2,"expiresAt":"2027-01-02T02:04:05Z"}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			app, auth := adminLicenseApp(fakeLicense{st: tc.st})
			if status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/license", nil, auth); status != http.StatusOK || body != tc.want {
				t.Fatalf("= %d %s\nwant %s", status, body, tc.want)
			}
		})
	}
}

func TestAdminLicenseNeedsTheSessionAndTheService(t *testing.T) {
	app, auth := adminLicenseApp(fakeLicense{})
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/license", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("without a session = %d", status)
	}
	app, auth = adminLicenseApp(nil)
	if status, _ := hookRequest(t, app, http.MethodGet, "/admin/v1/license", nil, auth); status != http.StatusNotFound {
		t.Fatalf("without a license = %d, want 404", status)
	}
}
