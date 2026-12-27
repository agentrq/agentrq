// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"net/http"

	"github.com/mustafaturan/monoflake"
)

// Closed is what the MCP servers are told of the closed accounts: see
// addon.ClosedAccounts. A nil one closes none.
type Closed struct {
	Is      func(userID int64) bool
	Message string
}

// Account is whether userID is closed.
func (c *Closed) Account(userID string) bool {
	return c != nil && c.Is(monoflake.IDFromBase62(userID).Int64())
}

// Refused answers a closed account's request to let an app in, and reports
// whether it did.
func (c *Closed) Refused(w http.ResponseWriter, userID string) bool {
	if !c.Account(userID) {
		return false
	}
	http.Error(w, c.Message, http.StatusForbidden)
	return true
}
