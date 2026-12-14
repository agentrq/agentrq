// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusteraccount records, in cluster mode, the account the cluster proxy
// stamped on a request into the set of accounts this instance owns.
package clusteraccount

import (
	"net"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

// Recorder takes an account the proxy routed here.
type Recorder interface {
	Record(account int64)
}

// New wraps next, around every route the server has, Fiber's and the
// mux's alike. The header is believed only from a trusted proxy's address:
// the peer as it connected, so New goes outside the middleware that
// rewrites RemoteAddr to the client.
func New(owned Recorder, trusted func(peer net.IP) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if account, ok := ownedaccounts.ParseAccount(r.Header.Get(clusterauth.HeaderAccount)); ok && trusted(peer(r)) {
				owned.Record(account)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func peer(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}
