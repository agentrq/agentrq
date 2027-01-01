// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpregistry

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// Each of these panics, having nothing to work with: without its recover the
// test binary ends.
func TestAPanicReadingTheCatalogueIsAnError(t *testing.T) {
	recoverytest.Want(t, "acp registry: reading the catalogue", func() {
		if _, err := (&Catalogue{}).read(context.Background()); !errors.Is(err, recovery.ErrPanicked) {
			t.Errorf("read = %v", err)
		}
	})
}
