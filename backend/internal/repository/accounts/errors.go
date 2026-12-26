// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accounts

// HeldBy lists the Postgres sessions that have what Hold waits for.
const HeldBy = "SELECT pid, application_name, state, query FROM pg_stat_activity WHERE pid IN (SELECT pid FROM pg_locks WHERE granted AND (locktype = 'advisory' OR relation = to_regclass('users')))"

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrHeld stops a move that another session keeps waiting.
	ErrHeld err = "gave up waiting to hold the accounts: another session, such as a dump of the database, a migration under way or a transaction left open, has the users table or the server's locks. End it, or let it finish, and start again. To find it: " + HeldBy
	// ErrNotMoved stops a start where an add-on keeps the accounts beside the
	// table they were to be moved out of.
	ErrNotMoved err = "an add-on keeps the accounts, but the users table is still there: the add-on must move its accounts and drop it"
	// ErrRootAccount is a change to root's account where it is not a row.
	ErrRootAccount err = "the root account is the server's own: it never changes, and nobody else has its id or address"
	// ErrRootIDTaken stops a start on a database where another account has
	// root's id, which no server gives out.
	ErrRootIDTaken err = "account id 1 is the root account's, but another account in the users table has it: before starting, restore a backup from before that, or follow \"The root account's id\" in the production setup guide"
)
