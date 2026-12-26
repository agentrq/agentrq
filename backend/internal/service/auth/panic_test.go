// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package auth

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
// A connection nobody asks about any more is told to close.
func TestAPanicAskingAboutAnOpenConnectionEndsIt(t *testing.T) {
	recoverytest.Want(t, "asking an add-on about an open connection", func() {
		<-addOnAuthenticator{}.Watch(context.Background(), nil)
	})
}
