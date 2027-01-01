// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package oauthconsent

import (
	"net/http"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// Closed is the closed accounts, as a consent page asks of them: see
// closedaccounts.Accounts.
type Closed interface {
	Notice(userID int64) *entity.AccountClosed
}

// Refused answers a closed account's request to let an app in, and reports
// whether it did. A nil c closes none.
func Refused(w http.ResponseWriter, c Closed, userID string) bool {
	if c == nil {
		return false
	}
	no := c.Notice(monoflake.IDFromBase62(userID).Int64())
	if no == nil {
		return false
	}
	http.Error(w, no.Message, http.StatusForbidden)
	return true
}
