// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package rekey

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrNewKey is a key nothing may be encrypted with anew.
	ErrNewKey err = "AGENTRQ_SECRETS_ENCRYPTION_KEY must be a key of your own, 32 bytes long"
	// ErrPublishedKey is a key anybody can read.
	ErrPublishedKey err = "AGENTRQ_SECRETS_ENCRYPTION_KEY is a value written in this server's files and guides: set a key of your own, for example from openssl rand -hex 16"
	// ErrNoOtherKey is no key to move from.
	ErrNoOtherKey err = "AGENTRQ_SECRETS_ENCRYPTION_KEY must hold two keys, 32 bytes each: put the new key first and the old one, which the database was written with, after a comma"
	// ErrSameKeys is nothing to move from or to.
	ErrSameKeys err = "the two keys in AGENTRQ_SECRETS_ENCRYPTION_KEY are the same: put the new key first and the old one after a comma"
	// ErrNoConfig is a database no server has stored its settings in.
	ErrNoConfig err = "this database holds no settings of a server: check that the command is run with the server's database settings"
	// ErrUnreadable is a value neither key opens.
	ErrUnreadable err = "neither key opens some values, so nothing was changed: put the key they were written with after the comma in AGENTRQ_SECRETS_ENCRYPTION_KEY, or run again with --skip-unreadable to leave them as they are"
	// ErrUnreadableSettings is a server's own settings neither key opens: no
	// server starts on them, so they are never left as they are.
	ErrUnreadableSettings err = "neither key opens the server's own settings, so nothing was changed: one of the two is not a key this database was written with"
	// ErrChanged is a row that changed between its read and its write.
	ErrChanged err = "a value changed while it was being encrypted again, so nothing was changed: run the command again"
	// ErrUncounted is a change that was made, with what it left not counted.
	ErrUncounted err = "the values were encrypted with the new key, but what is left could not be counted: run rekey --check"
	// ErrForeignAddOn is an add-on's sealed value in a database this server
	// is built without the add-on for.
	ErrForeignAddOn err = "the database holds encrypted values of an add-on this server is built without, so nothing was changed: run the command with the server that has the add-on"
	// ErrKeyLost is a server started without the key of its own that it ran
	// with.
	ErrKeyLost err = "AGENTRQ_SECRETS_ENCRYPTION_KEY is not set, and what this server has stored was encrypted with a key of its own: set that key, or if it is lost, a new one from openssl rand -hex 16, and connect Slack and GitLab again"
	// ErrUndeclaredColumn is an add-on's sealed value in a column its Sealed
	// does not name.
	ErrUndeclaredColumn err = "an add-on of this server keeps an encrypted value in a column it does not declare, so nothing was changed: upgrade the server"
)
