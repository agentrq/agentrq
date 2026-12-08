// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package extension

import "testing"

// Nothing registers in the open-source edition, and the registry says so.
func TestAnEmptyRegistryIsTheOpenSourceEdition(t *testing.T) {
	var r Registry
	if got := r.Edition(); got != OpenSource {
		t.Fatalf("edition = %q, want %q", got, OpenSource)
	}
	if Default() != Default() {
		t.Fatal("Default is not one registry")
	}
}

func TestAnEditionNamesItself(t *testing.T) {
	var r Registry
	r.SetEdition("commercial")
	if got := r.Edition(); got != "commercial" {
		t.Fatalf("edition = %q, want commercial", got)
	}
}
