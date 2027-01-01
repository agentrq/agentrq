// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusteraccounts

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicRetryingAGitSyncIsRecovered(t *testing.T) {
	recoverytest.Want(t, "[cluster] retrying an account's git sync", func() {
		GitSyncOnJoin(context.Background(), nil, nil)(1)
	})
}
