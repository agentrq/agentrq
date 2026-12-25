// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	"github.com/mustafaturan/monoflake"
)

// firstAccountID is the id the account was made with, for what is kept
// outside the server under it. agentrqd is one: it deletes a profile's
// custom agents, gateway and agent keys when the id it is told is not the
// one it has saved, and sends it back only in the connect header, which is
// read as the account's id now.
func (c *controller) firstAccountID(userID int64) int64 {
	if c.accountIDs != nil {
		if former := c.accountIDs.Former(userID); len(former) > 0 {
			return former[0]
		}
	}
	return userID
}

// AccountName names the account where more than one server's accounts can
// meet: Git Sync's folders on a branch, and the cache a browser keeps. It is
// the id the account was made with, so a change of its id leaves the name.
// Root is 1 on every new server, so there it is the moment root was made,
// which no other server's root shares.
func (c *controller) AccountName(ctx context.Context, userID int64) (string, error) {
	id := c.firstAccountID(userID)
	if id == rootaccount.ID {
		root, err := c.repository.SystemGetUser(ctx, id)
		if err != nil {
			return "", err
		}
		id = root.CreatedAt.UnixMicro()
	}
	return monoflake.ID(id).String(), nil
}
