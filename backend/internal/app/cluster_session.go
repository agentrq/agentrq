// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// sessionHome runs an API request of a session on another account only on the
// instance the proxy sends that account's requests to, and so an app's: a proxy that goes by the
// person would have this one work on an account it does not hold. Signing out
// and renewing the session run anywhere, or nobody could leave such a session.
func sessionHome(tokens auth.TokenService, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fiber matches a path in any letter case.
		path := strings.ToLower(r.URL.Path)
		if strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/api/v1/auth/") {
			if account := sessionAccountOf(tokens, r); account != "" {
				if stamped, ok := clusteraccount.Stamped(r); !ok || stamped != monoflake.IDFromBase62(account).Int64() {
					zlog.Warn().Str("path", svclog.Path(r.URL.Path)).Msg("[cluster] refused a session the proxy did not send to its account's instance")
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write(mapper.FromClusterErrorToHTTPResponse(internalapi.ErrorAccountMismatch))
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sessionAccountOf is the other account r is for, "" with none: its terminal
// ticket's, which the terminal prefers, an app's token's, which the API does,
// or else its session cookie's.
func sessionAccountOf(tokens auth.TokenService, r *http.Request) string {
	// A segment of base62 is told apart by its letters' case, so the path is
	// matched folded and read as sent.
	parts := strings.Split(r.URL.Path, "/")
	if n := len(parts); n > 3 && strings.EqualFold(parts[n-1], "terminal") && strings.EqualFold(parts[n-3], "sessions") {
		if ticket := r.URL.Query().Get("ticket"); ticket != "" {
			session := strconv.FormatUint(uint64(monoflake.IDFromBase62(parts[n-2]).Int64()), 10)
			claims, err := tokens.ValidateTerminalTicket(ticket, session)
			if err != nil {
				return ""
			}
			return claims.Account
		}
	}
	// Its own account too: the proxy knows it by nothing else in the request.
	if token := auth.AppToken(r.Header.Get("Authorization")); token != "" {
		return monoflake.ID(addon.AppTokenAccount(token)).String()
	}
	// The server's own check: whether they may is asked where it is served.
	who, err := auth.NewAuthenticator(tokens).Authenticate(r.Context(), auth.SessionCookie(tokens, auth.CookieValues(r, "at")))
	if err != nil {
		return ""
	}
	return who.Account
}
