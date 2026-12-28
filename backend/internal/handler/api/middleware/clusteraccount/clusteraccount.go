// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusteraccount records, in cluster mode, the account the cluster proxy
// stamped on a request into the set of accounts this instance owns, and
// keeps it on the request for Stamped. While the instance is fenced, it
// refuses such a request instead.
package clusteraccount

import (
	"context"
	"net"
	"net/http"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

// HeaderReason says why, to a browser, where the body may not.
const HeaderReason = "X-AgentRQ-Reason"

// Recorder takes an account the proxy routed here.
type Recorder interface {
	Record(account int64)
}

// New wraps next, around every route the server has, Fiber's and the
// mux's alike. The header is believed only from a trusted proxy's address:
// the peer as it connected, so New goes outside the middleware that
// rewrites RemoteAddr to the client, which is why the account a trusted
// proxy stamped is kept on the request's context, for Stamped.
//
// While fenced reports true, this instance owns no account, so a request the
// proxy stamped with one is account owner's work it must not do: it is
// refused with 503 cluster_fenced, before anything holds state for the
// account here. A request with no stamp is served as ever.
//
// The proxy knows that refusal by its exact body and else passes it on to the
// browser, so a lost database, while databaseAway reports true, is said in
// HeaderReason.
func New(owned Recorder, trusted func(peer net.IP) bool, fenced, databaseAway func() bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if account, ok := ownedaccounts.ParseAccount(r.Header.Get(clusterauth.HeaderAccount)); ok && trusted(peer(r)) {
				if fenced() {
					w.Header().Set("Content-Type", "application/json")
					if databaseAway() {
						w.Header().Set(HeaderReason, mapper.ReasonDatabaseAway)
						w.Header().Set("Retry-After", "5")
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write(mapper.FromClusterErrorToHTTPResponse(internalapi.ErrorFenced))
					return
				}
				owned.Record(account)
				r = r.WithContext(context.WithValue(r.Context(), stampKey{}, account))
			}
			next.ServeHTTP(w, r)
		})
	}
}

type stampKey struct{}

// Stamped is the account a trusted proxy stamped on r, as New read it;
// false when none did, or the header came from anyone else.
func Stamped(r *http.Request) (int64, bool) {
	account, ok := r.Context().Value(stampKey{}).(int64)
	return account, ok
}

func peer(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}
