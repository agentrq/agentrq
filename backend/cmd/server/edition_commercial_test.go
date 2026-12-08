// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build commercial

package main

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/extension"
)

// Built with -tags commercial, the server is the commercial edition.
func TestTheEditionIsCommercial(t *testing.T) {
	if got := extension.Default().Edition(); got != "commercial" {
		t.Fatalf("edition = %q, want commercial", got)
	}
}
