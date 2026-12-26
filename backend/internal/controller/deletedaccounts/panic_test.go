// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package deletedaccounts

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicOverDeletedAccountsIsRecovered(t *testing.T) {
	c := &controller{}
	recoverytest.Want(t, "accounts: closing a deleted account", func() { closeOne(nil, 1) })
	recoverytest.Want(t, "accounts: reading the deleted accounts", func() { c.refresh(context.Background()) })
	recoverytest.Want(t, "accounts: clearing the deleted accounts", func() { c.Run(context.Background(), Work{}) })
}
