// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package closedaccounts

import (
	"fmt"
	"slices"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// What a closed account can still do.

// personsRoutes are the signed-in person's own REST routes, by name, open
// whatever account is closed. Signing in and out need no session.
var personsRoutes = map[string]bool{
	"auth_user:read":           true,
	"account_settings:read":    true,
	"account:export":           true,
	"account:delete":           true,
	"push_subscription:delete": true,
}

// openMethods are what its agents and apps still do over MCP, connecting and
// hearing what a server has, beside sending notifications: a permission an
// agent asks for is recorded, for its person to answer once it is open.
var openMethods = map[string]bool{
	"initialize":            true,
	"server/discover":       true,
	"ping":                  true,
	"tools/list":            true,
	"prompts/list":          true,
	"logging/setLevel":      true,
	"resources/unsubscribe": true,
}

// Notice is what a closed account is told; nil for an open one.
func (a *Accounts) Notice(userID int64) *entity.AccountClosed {
	if !a.Closed(userID) {
		return nil
	}
	return &entity.AccountClosed{Message: a.p.Message, Pages: a.p.Pages}
}

// RefusesRoute is what a closed account is told on the signed-in REST route of
// that name; nil lets it through. A route not named here or by the add-on is
// refused, a new one among them.
func (a *Accounts) RefusesRoute(userID int64, route string) *entity.AccountClosed {
	if a == nil || personsRoutes[route] || route != "" && slices.Contains(a.p.Open, route) {
		return nil
	}
	return a.Notice(userID)
}

// RefusesMethod is RefusesRoute for an MCP method. The connection stays, and a
// request already open goes on.
func (a *Accounts) RefusesMethod(userID int64, method string) *entity.AccountClosed {
	if openMethods[method] || strings.HasPrefix(method, "notifications/") {
		return nil
	}
	return a.Notice(userID)
}

// Check refuses an add-on's rules that would leave a closed account with
// nowhere to go, or stand beside those of another, first.
func Check(p Params, first string) error {
	if first != "" {
		return fmt.Errorf("%s closes accounts already", first)
	}
	if p.List == nil || p.Message == "" || len(p.Pages) == 0 {
		return errIncomplete
	}
	return CheckPages("ClosedAccounts", p.Pages)
}

// CheckPages refuses one of who's pages that is no path of the web app.
func CheckPages(who string, pages []string) error {
	for _, page := range pages {
		if !strings.HasPrefix(page, "/") || strings.HasPrefix(page, "//") || strings.ContainsAny(page, "?#") {
			return fmt.Errorf("%s names the page %q, which is not a path of the web app", who, page)
		}
	}
	return nil
}
