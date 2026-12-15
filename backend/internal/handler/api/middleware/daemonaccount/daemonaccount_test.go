// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package daemonaccount

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOnlyAConnectNamingAnAccountIsServed(t *testing.T) {
	refused := 0
	h := Require(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }), func() { refused++ })

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/daemon/connect", nil))
	if rec.Code != http.StatusUnauthorized || strings.TrimSpace(rec.Body.String()) != "unauthorized" || refused != 1 {
		t.Errorf("no account: %d %q, refused %d", rec.Code, rec.Body.String(), refused)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/daemon/connect", nil)
	req.Header.Set(Header, "1kM8f")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTeapot || refused != 1 {
		t.Errorf("an account: %d, refused %d", rec.Code, refused)
	}
}
