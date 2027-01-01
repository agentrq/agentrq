// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package authz

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
// A connection nobody checks any more is told to close.
func TestAPanicCheckingAnOpenConnectionEndsIt(t *testing.T) {
	recoverytest.Want(t, "checking an open connection", func() {
		<-(&Checker{every: time.Millisecond}).Watch(context.Background(), nil, nil)
	})
}
