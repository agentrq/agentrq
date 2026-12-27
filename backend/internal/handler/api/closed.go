// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// What a closed account is refused, where an add-on closes accounts.

// HeaderAccountState marks a refusal as a closed account's, for the web app to
// show its page.
const HeaderAccountState = "X-AgentRQ-Account-State"

// Closed is what the server knows of the closed accounts: see
// addon.ClosedAccounts for each field.
type Closed struct {
	Is func(userID int64) bool
	// Watch is closed once the account is.
	Watch   func(ctx context.Context, userID int64) <-chan struct{}
	Pages   []string
	Message string
	Open    []string
}

// ownRoutes are the person's own, open whatever account is closed.
var ownRoutes = map[string]bool{
	"auth_user:read":           true,
	"account_settings:read":    true,
	"account:export":           true,
	"account:delete":           true,
	"push_subscription:delete": true,
}

// closedMiddleware refuses a closed account every signed-in route but those it
// keeps: a new route is closed by default. It comes right after
// authMiddleware, before anything is looked up.
func (h *handler) closedMiddleware() fiber.Handler {
	return func(c fiber.Ctx) error {
		route := c.Endpoint()
		// The web app's fallback, outside the API, is the one without a name.
		if route == nil || route.Name == "" && route.Path == "/*" {
			return c.Next()
		}
		if ownRoutes[route.Name] || route.Name != "" && slices.Contains(h.closed.Open, route.Name) || !h.closed.Is(accountWorkedOn(c)) {
			return c.Next()
		}
		c.Set(HeaderAccountState, "closed")
		return c.Status(fiber.StatusForbidden).JSON(h.closed.refusal())
	}
}

// accountWorkedOn is the account whose things the request works on.
func accountWorkedOn(c fiber.Ctx) int64 {
	return monoflake.IDFromBase62(SignedIn(c).UserID).Int64()
}

// refusal is the one body a closed account is answered with.
func (c *Closed) refusal() map[string]any {
	return map[string]any{"error": map[string]any{
		"message": c.Message,
		"code":    http.StatusForbidden,
		"reason":  "account_closed",
		"page":    c.Pages[0],
	}}
}

// ClosedStreams keeps a closed account from the live events next serves, and
// ends a stream open when its account closes. With no add-on that closes
// accounts it is next itself.
func ClosedStreams(closed *Closed, authn auth.Authenticator, tokens auth.TokenService, next http.Handler) http.Handler {
	if closed == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Who is not signed in is for next to answer.
		who, err := authn.Authenticate(r.Context(), auth.SessionCookie(tokens, auth.CookieValues(r, _accessCookie)))
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		userID := monoflake.IDFromBase62(who.UserID).Int64()
		if closed.Is(userID) {
			w.Header().Set("Content-Type", _mimeJSON)
			w.Header().Set(HeaderAccountState, "closed")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(closed.refusal())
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
