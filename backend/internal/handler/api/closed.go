// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/api"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// What a closed account is refused, where an add-on closes accounts.

// HeaderAccountState marks a refusal as a closed account's, for the web app to
// show its page.
const HeaderAccountState = "X-AgentRQ-Account-State"

// ClosedAccounts is what the REST API and the live events ask of the closed
// accounts: see closedaccounts.Accounts.
type ClosedAccounts interface {
	Notice(userID int64) *entity.AccountClosed
	RefusesRoute(userID int64, route string) *entity.AccountClosed
	// Watch is closed once the account is.
	Watch(ctx context.Context, userID int64) <-chan struct{}
}

// closedMiddleware asks about every signed-in route. It comes right after
// authMiddleware, before anything is looked up.
func (h *handler) closedMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		route := c.Endpoint()
		// The web app's fallback, outside the API, is the one without a name.
		if route == nil || route.Name == "" && route.Path == "/*" {
			return c.Next()
		}
		// What is open to somebody with no account of their own is, whatever
		// became of the one they had.
		if noAccountOf(c) != nil {
			return c.Next()
		}
		no := h.closed.RefusesRoute(accountWorkedOn(c), route.Name)
		if no == nil {
			return c.Next()
		}
		c.Set(HeaderAccountState, "closed")
		c.Set(fiber.HeaderContentType, _mimeJSON)
		return c.Status(fiber.StatusForbidden).Send(mapper.FromAccountClosedEntityToHTTPResponse(*no))
	}
}

// accountWorkedOn is the account whose things the request works on.
func accountWorkedOn(c fiber.Ctx) int64 {
	return monoflake.IDFromBase62(signedin.AccountID(c)).Int64()
}

// ClosedStreams keeps a closed account from the live events next serves, and
// ends a stream open when its account closes. With no add-on that closes
// accounts it is next itself.
func ClosedStreams(closed ClosedAccounts, authn auth.Authenticator, tokens auth.TokenService, next http.Handler) http.Handler {
	if closed == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One not identified here is answered here, as next would: next asks
		// again, and could be told who only after this could not.
		who, err := authn.Authenticate(r.Context(), auth.SessionCookie(tokens, auth.CookieValues(r, _accessCookie)))
		if errors.Is(err, auth.ErrUnavailable) {
			http.Error(w, auth.ErrUnavailable.Error(), http.StatusServiceUnavailable)
			return
		}
		if reason := auth.AccountRefused(err); reason != "" {
			w.Header().Set(auth.RefusalHeader, reason)
			http.Error(w, reason, http.StatusForbidden)
			return
		}
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		// A page of another account is refused for that by next, which opens
		// it no stream.
		if !who.ShowsAccount(auth.PageAccount(r)) {
			next.ServeHTTP(w, r)
			return
		}
		userID := monoflake.IDFromBase62(who.AccountID()).Int64()
		if no := closed.Notice(userID); no != nil {
			w.Header().Set("Content-Type", _mimeJSON)
			w.Header().Set(HeaderAccountState, "closed")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write(mapper.FromAccountClosedEntityToHTTPResponse(*no))
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		ended := closed.Watch(ctx, userID)
		recovery.Go("ending a closed account's stream", func() {
			select {
			case <-ended:
				cancel()
			case <-ctx.Done():
			}
		})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
