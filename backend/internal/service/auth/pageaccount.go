// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"cmp"
	"net/http"
)

const (
	// PageAccountHeader is the account a page was loaded for, and
	// PageAccountParam the same where a page can send no header: an event
	// stream or a socket.
	PageAccountHeader = "X-AgentRQ-Page-Account"
	PageAccountParam  = "pageAccount"
	// RefusalHeader marks a refusal about the account, apart from every other
	// answer of its status.
	RefusalHeader = "X-AgentRQ-Refusal"
)

const (
	// ErrPageAccount is a page that shows another account than the session's:
	// it may neither read nor write until it is loaded again.
	ErrPageAccount err = "another_account"
	// ErrOwnAccountOnly refuses what would make a credential of an account
	// alone, which would outlive its maker's work on it.
	ErrOwnAccountOnly err = "switch to your own account to do this"
	// ErrAccountHolderOnly refuses a program or a sign-in another's account
	// would keep: there is no switching away to save it, what runs it is there.
	ErrAccountHolderOnly err = "only the person whose account this is can do this"
)

// PageAccount is the account r's page says it shows, "" when it says none.
func PageAccount(r *http.Request) string {
	return cmp.Or(r.Header.Get(PageAccountHeader), r.URL.Query().Get(PageAccountParam))
}
