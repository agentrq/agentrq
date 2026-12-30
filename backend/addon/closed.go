// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import "context"

// ClosedAccounts says which accounts are closed. One add-on's alone.
//
// A closed account's person can sign in and out, read their account settings,
// use the pages the add-on names, export their data and delete their account.
// Everything else is refused with 403 and the reason account_closed, and
// nothing runs for the account until it is off the list again. Admins and root
// are never closed.
//
// The server holds the list in memory and reads it every 30 seconds, so
// closing takes up to that long. Call Host.ClosedAccountsChanged after opening
// one: every instance then reads the list within seconds. While the list
// cannot be read, the last one holds for 5 minutes, and then nobody is closed.
type ClosedAccounts struct {
	// List answers the ids of the accounts closed now. It is given 2 seconds,
	// and has to return when ctx ends: until it does, no other call is made.
	List func(ctx context.Context) ([]int64, error)
	// Pages are the web app's paths a closed account can use, such as
	// "/billing"; the person is sent to the first.
	Pages []string
	// Message is what a refusal says, to a person and to an agent.
	Message string
	// Welcome is for an add-on whose new accounts are closed until their owner
	// has done something: the welcome email says it in place of telling a new
	// account it is ready and to create a task. Plain text, one paragraph;
	// empty keeps the email as it is.
	Welcome string
	// Open are the names of the signed-in routes that stay open besides the
	// server's own for the person, such as those the pages call.
	Open []string
}
