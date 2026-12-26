// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/repository/accounts"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
)

// chooseAccounts sets the store the accounts are kept in: byAddOn, or the
// server's own when no add-on keeps them.
func chooseAccounts(ctx context.Context, db dbconn.DBConn, kept *accounts.Current, byAddOn addon.Accounts) error {
	store, err := accounts.Choose(db.Conn(ctx).WithContext(ctx), byAddOn)
	if err != nil {
		return fmt.Errorf("accounts: %w", err)
	}
	kept.Set(store)
	return nil
}

// rootOnlyWayBack is how to get everybody back where an add-on took the
// accounts: with it off, nobody but root has one.
const rootOnlyWayBack = "To have them, run it again, with a license that covers it. To go back to a release that signs people in itself, first make one start with the add-on's setting that puts the accounts back (its documentation names it)"

// warnOnlyRoot says how to get everybody back where an add-on took the
// accounts and does not keep them in this start: it is off, or its license
// has ended.
func warnOnlyRoot(store addon.Accounts) {
	if store == accounts.RootOnly() {
		zlog.Warn().Msg("[app] only root can sign in: an add-on took the accounts and is not running, and turning it off brings nobody back. " + rootOnlyWayBack)
	}
}

// warnAccountsUnused says how many accounts are kept and cannot sign in, where
// no add-on signs people in, and reports whether there are any.
func warnAccountsUnused(ctx context.Context, db dbconn.DBConn) bool {
	n, err := accounts.Others(db.Conn(ctx))
	switch {
	case err != nil:
		zlog.Warn().Err(err).Msg("[app] could not count the accounts that cannot sign in")
	case n > 0:
		zlog.Warn().Int64("accounts", n).Msg("[app] accounts other than root are kept and cannot sign in: only root signs in here. Nothing is deleted, and their agents and tokens go on working, but they are sent no email or push notifications. " +
			"To sign them in, run the agentrq-pro image, add a Pro license and set AGENTRQ_AUTHN_ENABLED=true")
	}
	return n > 0
}

// closeAccount closes what this instance holds open for a deleted account:
// its native ACP links, its workspaces' MCP servers, its browsers' sockets
// and its pages' streams. The links go first, as they work on the servers.
func closeAccount(
	acp interface {
		CloseAccount(userID, reason string) int
	},
	mcps interface{ RemoveAccount(userID string) int },
	browsers interface{ CloseAccount(userID int64) },
	pages interface{ CloseUser(userID string) },
) func(userID int64) {
	return func(userID int64) {
		id := monoflake.ID(userID).String()
		acp.CloseAccount(id, "the account was deleted")
		mcps.RemoveAccount(id)
		browsers.CloseAccount(userID)
		pages.CloseUser(id)
	}
}
