// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"
)

// The dashboard takes a reply for a turn's end only where some agent never
// posts the footer: with only native links attached, a reply is the agent
// talking while it works.
func TestEndsTurns(t *testing.T) {
	t.Run("nothing connected", func(t *testing.T) {
		replies := 0
		if permissionServer(t, &replies).EndsTurns() {
			t.Fatal("EndsTurns returned true with nothing connected, want false")
		}
	})

	t.Run("only an MCP agent", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		ps.addStreamingSession("mcp1")
		if ps.EndsTurns() {
			t.Fatal("EndsTurns returned true for an MCP agent, want false")
		}
	})

	t.Run("only a native link", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "link-token"})
		if !ps.EndsTurns() {
			t.Fatal("EndsTurns returned false for a native link, want true")
		}
	})

	t.Run("a native link and its own agent's MCP stream", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "link-token"})
		ps.addStreamingSession("tools")
		ps.setStreamToken("tools", "link-token")
		if !ps.EndsTurns() {
			t.Fatal("EndsTurns returned false with only the link's own stream, want true")
		}
	})

	t.Run("a native link and an MCP agent", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "link-token"})
		ps.addStreamingSession("tools")
		ps.setStreamToken("tools", "link-token")
		ps.addStreamingSession("claude")
		ps.setStreamToken("claude", "workspace-token")
		if ps.EndsTurns() {
			t.Fatal("EndsTurns returned true with an MCP agent attached too, want false")
		}
	})

	t.Run("a native link once it has detached", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
		ps.DetachAgentLink(context.Background(), "acp1:a")
		if ps.EndsTurns() {
			t.Fatal("EndsTurns returned true once nothing is attached, want false")
		}
	})
}

// A page loaded before an agent arrived learns the new answers from the agents
// event, the way it learns the agents themselves.
func TestTheAgentsEventSaysHowTurnsEnd(t *testing.T) {
	ps, events := newLinkServer(t)
	want := func(when string, supportsStop, endsTurns bool) {
		t.Helper()
		evt := nextEventOfType(t, events, "agent.agents")
		if evt.Payload["supportsStop"] != supportsStop || evt.Payload["endsTurns"] != endsTurns {
			t.Errorf("%s: supportsStop=%v endsTurns=%v, want %v %v",
				when, evt.Payload["supportsStop"], evt.Payload["endsTurns"], supportsStop, endsTurns)
		}
	}

	ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "link-token"})
	want("a native link attached", true, true)

	ps.addStreamingSession("claude")
	ps.setStreamToken("claude", "workspace-token")
	ps.refreshConnected()
	want("an MCP agent beside it", true, false)

	ps.removeStreamingSession("claude")
	ps.refreshConnected()
	want("the MCP agent gone", true, true)

	ps.DetachAgentLink(context.Background(), "acp1:a")
	want("the link gone", false, false)
}

func TestManager_EndsTurns(t *testing.T) {
	replies := 0
	srv := permissionServer(t, &replies)
	m := NewManager(func(int64, string) *WorkspaceServer { return srv })

	if m.EndsTurns(1) {
		t.Error("EndsTurns returned true for a workspace with no server running, want false")
	}
	m.Get(1, "user1")
	if m.EndsTurns(1) {
		t.Error("EndsTurns returned true with nothing connected, want false")
	}
	srv.AttachAgentLink(&fakeLink{id: "acp1:a"})
	if !m.EndsTurns(1) {
		t.Error("EndsTurns returned false with a native link attached, want true")
	}
}
