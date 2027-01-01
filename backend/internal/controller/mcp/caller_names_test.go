// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A call that names no agent, as the command line's, is made for the agent
// attached; for none when several different ones are.
func TestACallNamingNoAgentStandsForTheOneAttached(t *testing.T) {
	ps, _ := newLinkServer(t)
	attach := func(id, agent, name string) {
		ps.AttachAgentLink(&fakeLink{id: id})
		ps.HandleAgentIdentity(context.Background(), id, agentlink.IdentityReport{Agent: agent, Name: name})
	}
	want := func(names ...string) {
		t.Helper()
		if got := ps.callerNames(nil); !slices.Equal(got, names) {
			t.Errorf("names %v, want %v", got, names)
		}
	}
	want()
	attach("acp1:cli", "", cliClientName)
	want()
	attach("acp1:a", "codex-acp", "codex")
	want("codex-acp", "codex")
	attach("acp1:b", "codex-acp", "codex")
	want("codex-acp", "codex")
	attach("acp1:c", "gemini", "gemini-cli")
	want()
}
