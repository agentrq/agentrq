// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

func helpText(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	tc, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("help is %T", r.Content[0])
	}
	return tc.Text
}

// The memory tool's help says what an add-on adds, such as a team
// workspace's index, and nothing of it with none: the name fields end in
// its notes, and save's details carry its sentence about memory.md.
func TestMemoryHelpTakesTheAddOnsText(t *testing.T) {
	plain := &WorkspaceServer{}
	load := helpText(t, ActionHelp("memory", plain.memoryActions(), "load"))
	save := helpText(t, ActionHelp("memory", plain.memoryActions(), "save"))
	if strings.Contains(load+save, "team") || !strings.Contains(save, "[title](memory://<name>). Names are lowercase") {
		t.Errorf("with no add-on the help reads\n%s\n%s", load, save)
	}

	withNotes := &WorkspaceServer{}
	withNotes.SetMemoryHelp(MemoryHelp{LoadName: "Load note.", SaveName: "Save note.", SaveDetails: "Save sentence."})
	load = helpText(t, ActionHelp("memory", withNotes.memoryActions(), "load"))
	save = helpText(t, ActionHelp("memory", withNotes.memoryActions(), "save"))
	if !strings.Contains(load, "what else this workspace remembers. Load note.") || !strings.Contains(save, "what else this workspace remembers. Save note.") ||
		!strings.Contains(save, "[title](memory://<name>). Save sentence. Names are lowercase") {
		t.Errorf("with an add-on's notes the help reads\n%s\n%s", load, save)
	}
	// A note is the action's own: the other actions, and a copy made
	// before it, have none.
	a := NewToolAction("x", "X.", plain.handleLoadMemory)
	b := a.WithFieldNote("name", "B.").WithFieldNote("name", "")
	if a.notes != nil || b.notes["name"] != "B." {
		t.Errorf("notes %v, %v", a.notes, b.notes)
	}
}
