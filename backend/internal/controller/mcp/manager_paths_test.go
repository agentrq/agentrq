// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// A verdict for a workspace whose server is not loaded loads it; one whose
// server cannot be built is reported, not dropped.
func TestManager_SendPermissionVerdict(t *testing.T) {
	t.Run("a server that cannot be built", func(t *testing.T) {
		m := NewManager(func(int64, string) *WorkspaceServer { return nil })
		err := m.SendPermissionVerdict(context.Background(), 1, "user", byID(7, "req-1", "allow"))
		if err == nil || !strings.Contains(err.Error(), "workspace server 1 not found") {
			t.Fatalf("err = %v, want workspace server 1 not found", err)
		}
	})

	t.Run("a server loaded on demand", func(t *testing.T) {
		replies := 0
		ps := permissionServer(t, &replies)
		m := NewManager(func(int64, string) *WorkspaceServer { return ps })

		err := m.SendPermissionVerdict(context.Background(), 1, "user", byID(7, "req-unknown", "allow"))
		if err == nil || !strings.Contains(err.Error(), "unknown request ID") {
			t.Fatalf("err = %v, want the server's own unknown request ID", err)
		}
		if m.Get(1, "user") != ps {
			t.Error("the server loaded for the verdict was not kept")
		}
	})
}

// The agent snapshots are nil for a workspace with no server, and the
// server's own otherwise.
func TestManager_AgentSnapshots(t *testing.T) {
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		return &WorkspaceServer{workspaceID: workspaceID, userID: userID}
	})
	if m.AgentModels(1) != nil || m.AgentClient(1) != nil || m.Agents(1) != nil {
		t.Fatal("a workspace with no server reported an agent")
	}

	ps := m.Get(1, "user")
	ps.mcpServer = mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	if got := m.AgentModels(1); got != ps.AgentModels() {
		t.Errorf("AgentModels = %+v, want the server's %+v", got, ps.AgentModels())
	}
	if got := m.AgentClient(1); got != ps.AgentClient() {
		t.Errorf("AgentClient = %+v, want the server's %+v", got, ps.AgentClient())
	}
	ps.bus = eventbus.New()
	ps.agentIdentities = map[string]agentlink.ClientInfo{"acp1:a": {Agent: "codex-acp", Name: "codex"}}
	ps.AttachAgentLink(&fakeLink{id: "acp1:a"})
	if got := m.Agents(1); len(got) != 1 || got[0].Agent != "codex-acp" {
		t.Errorf("Agents = %+v, want the server's codex-acp", got)
	}
	if !m.IsAgentConnectedAs(1, "codex-acp") || m.IsAgentConnectedAs(1, "claude-code") {
		t.Error("IsAgentConnectedAs should name codex-acp alone")
	}
}

// startedLink is a link whose bridge said which machine session it is.
type startedLink struct {
	*fakeLink
	session int64
}

func (l startedLink) MachineSession() int64 { return l.session }

// An agent added by its own command is known by the session it was started as:
// neither name it goes by is the id it was added under.
func TestMachineSessionOf(t *testing.T) {
	ps := pushServer(t)
	m := NewManager(func(int64, string) *WorkspaceServer { return ps })
	if got := m.MachineSessionOf(1, "npx"); got != 0 {
		t.Errorf("with no server: %d", got)
	}
	m.Get(1, "user")
	ps.agentIdentities = map[string]agentlink.ClientInfo{
		"acp1:a": {Agent: "codex-acp", Name: "codex"}, "acp1:b": {Agent: "npx", Name: "my agent"}, "acp1:c": {Agent: "gemini", Name: "gemini"}}
	ps.AttachAgentLink(&fakeLink{id: "acp1:unnamed"})
	ps.AttachAgentLink(startedLink{&fakeLink{id: "acp1:a"}, 7})
	ps.AttachAgentLink(startedLink{&fakeLink{id: "acp1:b"}, 8})
	ps.AttachAgentLink(startedLink{&fakeLink{id: "acp1:c"}, 0})
	for agent, want := range map[string]int64{"codex-acp": 7, "npx": 8, "my agent": 8, "gemini": 0, "claude-code": 0} {
		if got := m.MachineSessionOf(1, agent); got != want {
			t.Errorf("MachineSessionOf(%q) = %d, want %d", agent, got, want)
		}
	}
}

func TestAction_String(t *testing.T) {
	for action, want := range map[Action]string{
		ActionMCPToolCall:          "tool_call",
		ActionMCPMethodCall:        "method_call",
		ActionMCPNotification:      "notification",
		ActionMCPConnect:           "connect",
		ActionMCPClearContext:      "clear_context",
		ActionMCPPlanUpdate:        "plan_update",
		ActionMCPToolCallError:     "tool_call_error",
		ActionMCPAgentToolCallFail: "agent_tool_call_fail",
		ActionMCPInitialize:        "initialize",
		ActionMCPReconnect:         "reconnect",
		Action(250):                "unknown",
	} {
		if got := action.String(); got != want {
			t.Errorf("Action(%d).String() = %q, want %q", action, got, want)
		}
	}
	if got := (MCPEvent{Action: ActionMCPConnect}).String(); got != "mcp_event:connect" {
		t.Errorf("MCPEvent.String() = %q, want mcp_event:connect", got)
	}
}

func TestClientIdentityFromRequest_NoRequestIsNobody(t *testing.T) {
	if got := clientIdentityFromRequest(nil); got != (clientIdentity{}) {
		t.Errorf("a nil request identified %+v", got)
	}
}
