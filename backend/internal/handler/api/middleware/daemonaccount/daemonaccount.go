// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package daemonaccount refuses, in cluster mode, an agentrqd connect that
// names no account, as the cluster proxy does: served, the machine would
// register on an instance its owner's pages may never reach.
package daemonaccount

import "net/http"

// Header names the account an agentrqd connect is for.
const Header = "X-AgentRQ-User-Id"

// Require answers a request without Header 401, telling refused, and
// passes every other to next.
func Require(next http.Handler, refused func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(Header) == "" {
			refused()
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
