// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package licenselock

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/license"
)

type state license.State

func (s state) State(context.Context) license.State { return license.State(s) }

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })

func serve(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestALockedServerRefusesTheUsersAPIAndTheAgents(t *testing.T) {
	h := New(state{Edition: license.Commercial, Status: license.StatusExpired, Locked: true})(ok)
	for _, p := range []string{"/api/v1/workspaces", "/api/acp/v1", "/api/v1/daemon/connect", "/mcp", "/mcp/abc"} {
		rec := serve(h, p)
		if rec.Code != http.StatusForbidden || rec.Header().Get(Header) != "locked" ||
			rec.Body.String() != `{"error":{"message":"This server's license has expired. Ask the server's admin to renew it.","code":403}}`+"\n" {
			t.Errorf("%s = %d %q %s", p, rec.Code, rec.Header().Get(Header), rec.Body)
		}
	}
	for _, p := range []string{"/api/v1/auth/user", "/api/v1/auth/refresh", "/admin/v1/license", "/auth/admin/login", "/", "/workspaces", "/mcpx"} {
		if rec := serve(h, p); rec.Code != http.StatusTeapot {
			t.Errorf("%s = %d, want it through", p, rec.Code)
		}
	}
}

func TestAnUnlockedServerOrNoLicenseLetsAllThrough(t *testing.T) {
	for _, h := range []http.Handler{New(state{Edition: license.Commercial, Status: license.StatusExpired})(ok), New(nil)(ok)} {
		if rec := serve(h, "/api/v1/workspaces"); rec.Code != http.StatusTeapot {
			t.Errorf("= %d", rec.Code)
		}
	}
}

func TestMessage(t *testing.T) {
	if got := Message(license.State{Status: license.StatusInvalid}); got != "This server's license is not valid. Ask the server's admin." {
		t.Error(got)
	}
}
