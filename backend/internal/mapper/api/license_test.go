// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/license"
)

func TestFromLicenseStateToHTTPResponse(t *testing.T) {
	if got, want := string(FromLicenseStateToHTTPResponse(license.State{Status: license.StatusUnset}, entity.LicenseSeats{})), `{"edition":"","setupRequired":true,"status":"unset","locked":false}`; got != want {
		t.Errorf("unset = %s", got)
	}
	ends := time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	got := string(FromLicenseStateToHTTPResponse(license.State{Edition: license.Commercial, Status: license.StatusExpired, Reason: "it ended",
		Key: &license.Key{Type: "commercial", ServerName: "a.example", Subject: "Acme", Limits: license.Limits{MaxUsers: 5, MaxRunningAgentsPerUser: 2}, ExpiresAt: ends}}, entity.LicenseSeats{}))
	want := `{"edition":"commercial","setupRequired":false,"status":"expired","reason":"it ended","locked":false,"key":{"type":"commercial","serverName":"a.example","subject":"Acme","addons":[],"maxUsers":5,"maxRunningAgentsPerUser":2,"expiresAt":"2027-01-02T02:04:05Z"}}`
	if got != want {
		t.Errorf("expired = %s", got)
	}
	got = string(FromLicenseStateToHTTPResponse(license.State{Edition: license.Commercial, Status: license.StatusOK, Key: &license.Key{Type: "commercial", AddOns: []string{"webhook"}}}, entity.LicenseSeats{}))
	if want := `{"edition":"commercial","setupRequired":false,"status":"ok","locked":false,"key":{"type":"commercial","serverName":"","addons":["webhook"],"maxUsers":0,"maxRunningAgentsPerUser":0}}`; got != want {
		t.Errorf("never ends = %s", got)
	}
	got = string(FromLicenseStateToHTTPResponse(license.State{Edition: license.Commercial, Status: license.StatusExpired, GraceEnds: ends}, entity.LicenseSeats{}))
	if want := `{"edition":"commercial","setupRequired":false,"status":"expired","locked":false,"locksAt":"2027-01-02T02:04:05Z"}`; got != want {
		t.Errorf("in its grace = %s", got)
	}
	got = string(FromLicenseStateToHTTPResponse(license.State{Edition: license.Commercial, Status: license.StatusInvalid, Locked: true, GraceEnds: ends}, entity.LicenseSeats{}))
	if want := `{"edition":"commercial","setupRequired":false,"status":"invalid","locked":true}`; got != want {
		t.Errorf("locked = %s", got)
	}
	// The number of accounts goes with a key that limits them, none included.
	got = string(FromLicenseStateToHTTPResponse(license.State{Edition: license.Commercial, Status: license.StatusOK,
		Key: &license.Key{Limits: license.Limits{MaxUsers: 10}}}, entity.LicenseSeats{Max: 10}))
	if want := `"accounts":0`; !strings.Contains(got, want) {
		t.Errorf("limited = %s", got)
	}
	// Seats counted under a key that was saved after the state was read, or
	// gone since, are left out: the page reads the key beside them.
	for _, key := range []*license.Key{nil, {}} {
		got = string(FromLicenseStateToHTTPResponse(license.State{Status: license.StatusOK, Key: key}, entity.LicenseSeats{Accounts: 3, Max: 10}))
		if strings.Contains(got, "accounts") {
			t.Errorf("key %v = %s", key, got)
		}
	}
}
