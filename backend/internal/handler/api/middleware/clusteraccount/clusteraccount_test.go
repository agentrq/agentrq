// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusteraccount

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
)

func TestOnlyATrustedProxysAccountIsRecorded(t *testing.T) {
	resolver, err := clientip.New("10.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote, account string
		want                  bool
	}{
		{"trusted proxy", "10.1.2.3:5555", "42", true},
		{"trusted proxy, no port", "10.1.2.3", "42", true},
		{"anyone else", "203.0.113.9:5555", "42", false},
		{"no account", "10.1.2.3:5555", "", false},
		{"not an account key", "10.1.2.3:5555", "abc", false},
		{"not an address", "somewhere:5555", "42", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owned := ownedaccounts.New(nil)
			served := false
			var stamped int64
			var isStamped bool
			h := New(owned, resolver.Trusted)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				served = true
				stamped, isStamped = Stamped(r)
			}))
			r := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream", nil)
			r.RemoteAddr = tc.remote
			if tc.account != "" {
				r.Header.Set("X-AgentRQ-Account", tc.account)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if !served {
				t.Error("the request was not served")
			}
			if owned.Owns(42) != tc.want || (tc.want != (owned.Len() == 1)) {
				t.Errorf("owns 42 = %v, len %d", owned.Owns(42), owned.Len())
			}
			// The handler sees the stamp only when the set took it.
			if isStamped != tc.want || (tc.want && stamped != 42) {
				t.Errorf("Stamped = %d, %v", stamped, isStamped)
			}
		})
	}
}
