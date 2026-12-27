// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"net/http"
	"strings"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clusteraccount"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	svclog "github.com/agentrq/agentrq/backend/internal/service/log"
)

// sessionHome runs an API request of a session on another account only on the
// instance the proxy sends that account's requests to: a proxy that goes by the
// person would have this one work on an account it does not hold. Signing out
// and renewing the session run anywhere, or nobody could leave such a session.
func sessionHome(tokens auth.TokenService, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fiber matches a path in any letter case.
		path := strings.ToLower(r.URL.Path)
		if strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/api/v1/auth/") {
			token := auth.SessionCookie(tokens, auth.CookieValues(r, "at"))
			// The server's own check: whether they may is asked where it is served.
			if who, err := auth.NewAuthenticator(tokens).Authenticate(r.Context(), token); err == nil && who.Account != "" {
				if stamped, ok := clusteraccount.Stamped(r); !ok || stamped != monoflake.IDFromBase62(who.Account).Int64() {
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
