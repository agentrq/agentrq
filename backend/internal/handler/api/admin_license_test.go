// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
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
	return app, map[string]string{"Authorization": "Bearer " + h.adminToken(entity.AdminSession{ID: entity.SuperAdminID}, time.Now().Add(time.Minute))}
}

func TestAdminLicense(t *testing.T) {
	ends := time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	for name, tc := range map[string]struct {
		st   license.State
		want string
	}{
		"not chosen yet": {license.State{Status: license.StatusUnset}, `{"edition":"","setupRequired":true,"status":"unset","locked":false}`},
		"a key that never ends": {
			license.State{Edition: license.Commercial, Status: license.StatusOK, Key: &license.Key{Type: "commercial", ServerName: "a.example"}},
			`{"edition":"commercial","setupRequired":false,"status":"ok","locked":false,"key":{"type":"commercial","serverName":"a.example","addons":[],"maxUsers":0,"maxRunningAgentsPerUser":0}}`,
		},
		"an expired key": {
			license.State{Edition: license.NonCommercial, Status: license.StatusExpired, Reason: "it ended", Key: &license.Key{
				Type: "polyform-noncommercial", ServerName: "a.example", Subject: "Acme", AddOns: []string{"webhook"},
				Limits: license.Limits{MaxUsers: 5, MaxRunningAgentsPerUser: 2}, ExpiresAt: ends,
			}},
			`{"edition":"polyform-noncommercial","setupRequired":false,"status":"expired","reason":"it ended","locked":false,"key":{"type":"polyform-noncommercial","serverName":"a.example","subject":"Acme","addons":["webhook"],"maxUsers":5,"maxRunningAgentsPerUser":2,"expiresAt":"2027-01-02T02:04:05Z"}}`,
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

// Every user is told of a licensed edition whose key does not hold: when it
// will lock through an expired key's grace, and that it has after.
func TestAuthenticatedUserCarriesTheLicenseNotice(t *testing.T) {
	ends := time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	for name, tc := range map[string]struct {
		lic  license.Service
		want string
	}{
		"no license":    {nil, ``},
		"AGPL":          {fakeLicense{st: license.State{Edition: license.AGPL, Status: license.StatusNotNeeded}}, ``},
		"a current key": {fakeLicense{st: license.State{Edition: license.Commercial, Status: license.StatusOK}}, ``},
		"in its grace": {fakeLicense{st: license.State{Edition: license.Commercial, Status: license.StatusExpired, GraceEnds: ends}},
			`"license":{"locked":false,"message":"This server's license has expired. Ask the server's admin to renew it.","locksAt":"2027-01-02T02:04:05Z"}`},
		"locked": {fakeLicense{st: license.State{Edition: license.NonCommercial, Status: license.StatusInvalid, Locked: true}},
			`"license":{"locked":true,"message":"This server's license is not valid. Ask the server's admin."}`},
	} {
		t.Run(name, func(t *testing.T) {
			h := &handler{license: tc.lic}
			app := fiber.New()
			app.Get("/auth/user", func(c fiber.Ctx) error {
				signedin.Set(c, "u1", "u1")
				return h.getAuthenticatedUser()(c)
			})
			status, body := hookRequest(t, app, http.MethodGet, "/auth/user", nil, nil)
			if status != http.StatusOK || (tc.want == "" && strings.Contains(body, `"license"`)) || !strings.Contains(body, tc.want) {
				t.Fatalf("= %d %s", status, body)
			}
		})
	}
}
