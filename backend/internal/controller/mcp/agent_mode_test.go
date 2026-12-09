// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// cursorModes is what Cursor offers, its current mode Agent.
var cursorModes = agentlink.ModeReport{
	SessionID: "s1", CurrentMode: "agent",
	Modes: []agentlink.Mode{{ID: "agent", Name: "Agent"}, {ID: "plan", Name: "Plan", Description: "Read-only planning"}, {ID: "ask", Name: "Ask"}},
}

// modeEvent reads events until the next agent.mode one.
func modeEvent(t *testing.T, sub chan []byte) busEvent {
	t.Helper()
	for {
		if evt := readEvent(t, sub); evt.Type == "agent.mode" {
			return evt
		}
	}
}

func TestHandleAgentMode(t *testing.T) {
	t.Run("publishes the modes camelCase with a base62 workspace id and each agent's own, only when they changed", func(t *testing.T) {
		ps, sub, _ := linkedEffortServer(t, "acp1:a")
		ps.HandleAgentIdentity(context.Background(), "acp1:a", agentlink.IdentityReport{Agent: "cursor", Name: "cursor"})
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)

		evt := modeEvent(t, sub)
		if evt.Payload["workspaceId"] != monoflake.ID(ps.workspaceID).String() || evt.Payload["currentMode"] != "agent" {
			t.Fatalf("event payload = %+v", evt.Payload)
		}
		modes, _ := evt.Payload["modes"].([]any)
		if second, _ := modes[1].(map[string]any); len(modes) != 3 || second["id"] != "plan" || second["description"] != "Read-only planning" {
			t.Fatalf("modes = %+v", modes)
		}
		agents, _ := evt.Payload["agents"].([]any)
		if len(agents) != 1 {
			t.Fatalf("agents = %+v, want the one link", agents)
		}
		if mode, _ := agents[0].(map[string]any)["mode"].(map[string]any); mode == nil || mode["currentMode"] != "agent" {
			t.Fatalf("the agent's entry = %+v, want its own modes", agents[0])
		}
		if st := ps.Agents(); len(st) != 1 || st[0].Mode == nil || st[0].Mode.CurrentMode != "agent" {
			t.Fatalf("Agents() = %+v, want the link's modes", st)
		}

		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		expectNoEvent(t, sub)
	})

	t.Run("a withdrawal publishes an empty list, or what another session still offers", func(t *testing.T) {
		ps, sub, _ := linkedEffortServer(t, "acp1:a", "acp1:b")
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		modeEvent(t, sub)

		ps.HandleAgentMode(context.Background(), "acp1:a", agentlink.ModeReport{SessionID: "s1"})
		if evt := modeEvent(t, sub); len(evt.Payload["modes"].([]any)) != 0 {
			t.Fatalf("withdrawal payload = %+v, want no modes", evt.Payload)
		}
		if ps.AgentMode() != nil {
			t.Fatal("AgentMode is not nil after the only offer was withdrawn")
		}

		other := cursorModes
		other.CurrentMode = "plan"
		ps.HandleAgentMode(context.Background(), "acp1:b", other)
		modeEvent(t, sub)
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		modeEvent(t, sub)
		ps.HandleAgentMode(context.Background(), "acp1:a", agentlink.ModeReport{SessionID: "s1"})
		if evt := modeEvent(t, sub); evt.Payload["currentMode"] != "plan" {
			t.Fatalf("withdrawal payload = %+v, want b's offer still shown", evt.Payload)
		}
	})

	t.Run("forgets sessions that left, and says so when one that offered modes ends", func(t *testing.T) {
		ps, sub, _ := linkedEffortServer(t, "acp1:a", "acp1:b")
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		modeEvent(t, sub)
		ps.DetachAgentLink(context.Background(), "acp1:a")
		if evt := modeEvent(t, sub); len(evt.Payload["modes"].([]any)) != 0 {
			t.Fatalf("payload after the link left = %+v, want no modes", evt.Payload)
		}
		ps.HandleAgentMode(context.Background(), "acp1:b", cursorModes)
		ps.agentModeMu.RLock()
		_, kept := ps.agentMode["acp1:a"]
		ps.agentModeMu.RUnlock()
		if kept {
			t.Fatal("a detached link's modes were kept")
		}
	})
}

func TestSetAgentMode(t *testing.T) {
	t.Run("refuses when nothing offers modes", func(t *testing.T) {
		ps, _, _ := linkedEffortServer(t, "acp1:a")
		err := ps.SetAgentMode(context.Background(), "", "plan")
		if !errors.Is(err, ErrModeSelectUnsupported) || err.Error() != "the connected agent does not offer a choice of mode" {
			t.Fatalf("err = %v, want ErrModeSelectUnsupported", err)
		}
	})

	t.Run("refuses a mode the agent did not offer", func(t *testing.T) {
		ps, _, links := linkedEffortServer(t, "acp1:a")
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		if err := ps.SetAgentMode(context.Background(), "", "yolo"); !errors.Is(err, ErrModeNotOffered) {
			t.Fatalf("err = %v, want ErrModeNotOffered", err)
		}
		if len(links[0].modes) != 0 {
			t.Fatalf("the link was asked %v", links[0].modes)
		}
	})

	t.Run("reaches the link that offered it, without recording the switch", func(t *testing.T) {
		ps, _, links := linkedEffortServer(t, "acp1:a")
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		if err := ps.SetAgentMode(context.Background(), "", "plan"); err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if len(links[0].modes) != 1 || links[0].modes[0] != "s1/plan" {
			t.Fatalf("link modes were %v, want [s1/plan]", links[0].modes)
		}
		if got := ps.AgentMode().CurrentMode; got != "agent" {
			t.Fatalf("CurrentMode = %q, want the agent's last report", got)
		}
	})

	t.Run("reports a link that could not be reached", func(t *testing.T) {
		ps, _, links := linkedEffortServer(t, "acp1:a")
		links[0].unreachable = true
		ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
		if err := ps.SetAgentMode(context.Background(), "", "plan"); !errors.Is(err, ErrModeSetNotDelivered) {
			t.Fatalf("err = %v, want ErrModeSetNotDelivered", err)
		}
	})
}

func TestPruneAgentModeKeepsEverythingBetweenConnections(t *testing.T) {
	snapshots := map[string]agentlink.ModeSnapshot{"gone": {CurrentMode: "agent"}}
	pruneAgentMode(snapshots, nil)
	if len(snapshots) != 1 {
		t.Fatal("a report was dropped while no session was live")
	}
}
