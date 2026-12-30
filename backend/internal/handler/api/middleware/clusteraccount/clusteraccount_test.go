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
			h := New(owned, resolver.Trusted, func() bool { return false }, func() bool { return false })(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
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

// Fenced, a request a trusted proxy stamped is refused before it is served
// or recorded; one stamped by anyone else, or not at all, is served.
func TestAFencedInstanceRefusesStampedRequests(t *testing.T) {
	resolver, err := clientip.New("10.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	owned := ownedaccounts.New(nil)
	served := 0
	h := New(owned, resolver.Trusted, func() bool { return true }, func() bool { return false })(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
	for _, tc := range []struct {
		remote, account string
		want            int
	}{
		{"10.1.2.3:5555", "42", http.StatusServiceUnavailable},
		{"203.0.113.9:5555", "42", http.StatusOK},
		{"10.1.2.3:5555", "", http.StatusOK},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream", nil)
		r.RemoteAddr = tc.remote
		if tc.account != "" {
			r.Header.Set("X-AgentRQ-Account", tc.account)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %q = %d, want %d", tc.remote, tc.account, w.Code, tc.want)
		}
		if tc.want == http.StatusServiceUnavailable && (w.Body.String() != `{"error":"cluster_fenced"}` || w.Header().Get("Content-Type") != "application/json" || w.Header().Get(HeaderReason) != "") {
			t.Errorf("the refusal = %s %q", w.Body.String(), w.Header().Get("Content-Type"))
		}
	}
	if served != 2 || owned.Len() != 0 {
		t.Errorf("served %d, owned %d", served, owned.Len())
	}
}

// The proxy knows the refusal by its exact body, so why it is fenced goes in
// headers.
func TestAFencedInstanceWithNoDatabaseSaysSo(t *testing.T) {
	resolver, err := clientip.New("10.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	yes := func() bool { return true }
	r := httptest.NewRequest(http.MethodGet, "/api/v1/workspaces", nil)
	r.RemoteAddr = "10.1.2.3:5555"
	r.Header.Set("X-AgentRQ-Account", "42")
	w := httptest.NewRecorder()
	New(ownedaccounts.New(nil), resolver.Trusted, yes, yes)(http.NotFoundHandler()).ServeHTTP(w, r)
	if w.Body.String() != `{"error":"cluster_fenced"}` {
		t.Errorf("the body is %s", w.Body)
	}
	if got := w.Header().Get("X-AgentRQ-Reason") + " " + w.Header().Get("Retry-After"); got != "databaseAway 5" {
		t.Errorf("the headers say %q", got)
	}
}
