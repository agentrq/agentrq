// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/appconfig"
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

// unusedAccounts counts the accounts nobody can sign in to, where store is
// root's alone.
func unusedAccounts(ctx context.Context, db dbconn.DBConn, store addon.Accounts) accounts.Kept {
	if store != accounts.RootOnly() {
		return accounts.Kept{}
	}
	kept, err := accounts.Unused(db.Conn(ctx))
	if err != nil {
		zlog.Warn().Err(err).Msg("[app] could not count the accounts that cannot sign in")
	}
	return kept
}

// warnUnused says how many accounts are kept and not used, and how to get
// them back. off is that the add-on to sign them in is on but not running: a
// fault to repair, unlike a server without one, which addOnAuthn says more of.
// No email reaches them either way, as the server has no address for them.
func warnUnused(kept accounts.Kept, off bool) {
	if kept.Accounts == 0 {
		return
	}
	if off {
		// Push still goes out, as an add-on that only fails keeps nobody out.
		zlog.Error().Int64("accounts", kept.Accounts).Msg("[app] a fault to repair: the add-on that signs people in is on but not running, " +
			"so accounts other than root cannot sign in and are sent no email (push notifications still reach them). " +
			"Nothing is deleted, and their agents and tokens go on working. Run it, with a license that covers it")
		return
	}
	text := "[app] accounts other than root are kept and not used: they cannot sign in. Nothing is deleted, and their agents and tokens go on working. " +
		"To bring them back, run the agentrq-pro image, add a Pro license and set AGENTRQ_AUTHN_ENABLED=true. " +
		"Until then they are sent no email or push notifications"
	if kept.Moved {
		text += ". " + rootOnlyWayBack
	}
	zlog.Warn().Int64("accounts", kept.Accounts).Msg(text)
}

// accountsUnused tells the admin's config page how many accounts are kept and
// not used.
func accountsUnused(stored appconfig.Controller, n int64) {
	if stored != nil {
		stored.AccountsUnused(n)
	}
}

// closeAccount closes what this instance holds open for a deleted account:
// its native ACP links, its workspaces' MCP servers, its browsers' sockets,
// its open terminals and its pages' streams. The streams end first, as closing
// a socket may wait for one that stopped reading; then the links, which work on
// the servers. Browsers, terminals and streams also close what a deleted person
// has open of another account.
func closeAccount(
	acp interface {
		CloseAccount(userID, reason string) int
	},
	mcps interface{ RemoveAccount(userID string) int },
	browsers, terminals interface{ CloseAccount(userID int64) },
	pages interface{ CloseUser(userID string) },
) func(userID int64) {
	return func(userID int64) {
		id := monoflake.ID(userID).String()
		pages.CloseUser(id)
		acp.CloseAccount(id, "the account was deleted")
		mcps.RemoveAccount(id)
		browsers.CloseAccount(userID)
		terminals.CloseAccount(userID)
	}
}

// closeEmptied closes what this instance holds open for an account just
// emptied, as closeAccount does, but: its workspaces are deleted, so what an
// agent waits on there is answered no, and its pages stay open to hear of it,
// as its person is still signed in.
func closeEmptied(
	acp interface {
		CloseAccount(userID, reason string) int
	},
	mcps interface {
		Delete(workspaceID int64)
		RemoveAccount(userID string) int
	},
	browsers, terminals interface{ CloseOpen(userID int64) },
) func(userID int64, workspaceIDs []int64) {
	return func(userID int64, workspaceIDs []int64) {
		id := monoflake.ID(userID).String()
		acp.CloseAccount(id, "the account was emptied")
		for _, w := range workspaceIDs {
			mcps.Delete(w)
		}
		mcps.RemoveAccount(id)
		browsers.CloseOpen(userID)
		terminals.CloseOpen(userID)
	}
}
