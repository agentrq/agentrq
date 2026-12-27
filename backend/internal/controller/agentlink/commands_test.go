// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import "testing"

func TestCommandsSnapshotOpens(t *testing.T) {
	s := &CommandsSnapshot{Commands: []Command{{Name: "web"}, {Name: ""}}}
	for text, want := range map[string]bool{
		"/web": true, "/web agent protocol": true, "/web\nmore": true,
		"/webs": false, "/": false, "/ web": false, "web": false, "": false, "/etc/hosts": false,
	} {
		if got := s.Opens(text); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	if (*CommandsSnapshot)(nil).Opens("/web") {
		t.Error("an agent that advertises nothing has a command")
	}
}
