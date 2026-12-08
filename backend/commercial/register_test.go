// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package commercial

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/extension"
)

func TestRegisterNamesTheCommercialEdition(t *testing.T) {
	var r extension.Registry
	Register(&r)
	if got := r.Edition(); got != Edition {
		t.Fatalf("edition = %q, want %q", got, Edition)
	}
}
