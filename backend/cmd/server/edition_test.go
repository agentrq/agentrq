// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !commercial

package main

import (
	"testing"

	"github.com/agentrq/agentrq/backend/internal/extension"
)

// Built with no tag, the server is the open-source edition: nothing registers.
func TestTheEditionIsOpenSource(t *testing.T) {
	if got := extension.Default().Edition(); got != extension.OpenSource {
		t.Fatalf("edition = %q, want %q", got, extension.OpenSource)
	}
}
