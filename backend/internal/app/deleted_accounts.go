// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/deletedaccounts"
)

// newDeletedAccounts follows the deleted accounts, those there now read
// before a request with one of their tokens is.
func newDeletedAccounts(ctx context.Context, repo deletedaccounts.Repository) (deletedaccounts.Controller, error) {
	c := deletedaccounts.New(deletedaccounts.Params{Repository: repo})
	if err := c.Load(ctx); err != nil {
		return nil, fmt.Errorf("deleted accounts: %w", err)
	}
	return c, nil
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
