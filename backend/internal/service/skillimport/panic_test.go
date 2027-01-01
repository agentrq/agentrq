// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package skillimport

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicReadingAFileFailsTheImport(t *testing.T) {
	recoverytest.Want(t, "skill import: reading a file", func() {
		err := (&service{}).readEntries(context.Background(), "", "", "", []entry{{path: "a"}}, []int{0})
		if !errors.Is(err, recovery.ErrPanicked) {
			t.Errorf("readEntries = %v", err)
		}
	})
}
