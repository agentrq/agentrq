// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "github.com/mustafaturan/monoflake"

// AccountName names the account outside the database: to agentrqd, which
// deletes a profile's custom agents and keys when the name is not the one it
// saved, on a Git Sync branch, and in a browser's cache. It is the id the
// account had before it was moved, where it was, so nothing kept under that
// is lost: the last one, as what it has now was made under that.
func (c *controller) AccountName(userID int64) string {
	if c.accountIDs != nil {
		if former := c.accountIDs.Former(userID); len(former) > 0 {
			userID = former[len(former)-1]
		}
	}
	return monoflake.ID(userID).String()
}
