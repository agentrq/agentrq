// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"strings"
	"testing"
)

// A memory written another way is held to saveMemory's rules.
func TestMemoryRule(t *testing.T) {
	if name, err := MemoryRule(" Notes.MD ", "# n"); err != nil || name != "notes.md" {
		t.Errorf("MemoryRule = %q, %v; want the name folded", name, err)
	}
	if _, err := MemoryRule("notes", "# n"); err == nil || !strings.Contains(err.Error(), "is not usable") {
		t.Errorf("a name with no .md = %v", err)
	}
	if _, err := MemoryRule("notes.md", strings.Repeat("x", MaxMemoryBytes+1)); err == nil || !strings.Contains(err.Error(), "the limit is") {
		t.Errorf("a memory over the cap = %v", err)
	}
}
