// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
	"github.com/gofiber/fiber/v3"
)

// fakeLicense answers State with st.
type fakeLicense struct {
	license.Service
	st license.State
}

func (f fakeLicense) State(context.Context) license.State { return f.st }

// seatsCrud answers LicenseSeats with seats, and remembers whether it was
// asked to count now.
type seatsCrud struct {
	crud.Controller
	seats entity.LicenseSeats
	err   error
	fresh []bool
}

func (s *seatsCrud) LicenseSeats(_ context.Context, fresh bool) (entity.LicenseSeats, error) {
	s.fresh = append(s.fresh, fresh)
	return s.seats, s.err
}

func adminLicenseApp(l license.Service, seats ...*seatsCrud) (*fiber.App, map[string]string) {
	app := fiber.New()
	h := &handler{rootToken: "s3cret", license: l, crud: append(seats, &seatsCrud{})[0]}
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

// The admin is told how many accounts there are against the license's number,
// counted now; a count that fails leaves the key to be seen.
func TestAdminLicenseSaysHowManyAccounts(t *testing.T) {
	st := license.State{Edition: license.Commercial, Status: license.StatusOK, Key: &license.Key{Type: "commercial", Limits: license.Limits{MaxUsers: 10}}}
	for name, tc := range map[string]struct {
		seats *seatsCrud
		want  string
	}{
		"more than allowed": {&seatsCrud{seats: entity.LicenseSeats{Accounts: 12, Max: 10}}, `"maxUsers":10,"maxRunningAgentsPerUser":0},"accounts":12}`},
		"the count fails":   {&seatsCrud{err: errors.New("down")}, `"maxUsers":10,"maxRunningAgentsPerUser":0}}`},
	} {
		t.Run(name, func(t *testing.T) {
			app, auth := adminLicenseApp(fakeLicense{st: st}, tc.seats)
			status, body := hookRequest(t, app, http.MethodGet, "/admin/v1/license", nil, auth)
			if status != http.StatusOK || !strings.HasSuffix(body, tc.want) || !slices.Equal(tc.seats.fresh, []bool{true}) {
				t.Fatalf("= %d %s, asked %v", status, body, tc.seats.fresh)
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
	current := fakeLicense{st: license.State{Edition: license.Commercial, Status: license.StatusOK}}
	over := entity.LicenseSeats{Accounts: 4, Max: 3}
	const tooMany = `"license":{"locked":false,"message":"This server has more people than its license allows. Ask the server's admin."}`
	for name, tc := range map[string]struct {
		lic   license.Service
		want  string
		seats entity.LicenseSeats
		err   error
	}{
		"no license":         {lic: nil, seats: over},
		"AGPL":               {lic: fakeLicense{st: license.State{Edition: license.AGPL, Status: license.StatusNotNeeded}}, seats: over},
		"a current key":      {lic: current},
		"as many as allowed": {lic: current, seats: entity.LicenseSeats{Accounts: 3, Max: 3}},
		"one too many":       {lic: current, seats: over, want: tooMany},
		"the count fails":    {lic: current, err: errors.New("down")},
		"in its grace, and too many": {seats: over, lic: fakeLicense{st: license.State{Edition: license.Commercial, Status: license.StatusExpired, GraceEnds: ends}},
			want: `"license":{"locked":false,"message":"This server's license has expired. Ask the server's admin to renew it.","locksAt":"2027-01-02T02:04:05Z"}`},
		"locked": {seats: over, lic: fakeLicense{st: license.State{Edition: license.NonCommercial, Status: license.StatusInvalid, Locked: true}},
			want: `"license":{"locked":true,"message":"This server's license is not valid. Ask the server's admin."}`},
	} {
		t.Run(name, func(t *testing.T) {
			h := &handler{license: tc.lic, crud: &seatsCrud{seats: tc.seats, err: tc.err}}
			app := fiber.New()
			app.Get("/auth/user", func(c fiber.Ctx) error {
				signedin.Set(c, "u1", "u1")
				return h.getAuthenticatedUser()(c)
			})
			status, body := hookRequest(t, app, http.MethodGet, "/auth/user", nil, nil)
			if status != http.StatusOK || (tc.want == "" && strings.Contains(body, `"license"`)) || !strings.Contains(body, tc.want) || strings.Count(body, `"message"`) > 1 {
				t.Fatalf("= %d %s", status, body)
			}
		})
	}
}
