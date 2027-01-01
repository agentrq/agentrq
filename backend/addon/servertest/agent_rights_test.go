// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

func TestAddOnToolsOnASecondAccount(t *testing.T) {
	action := addon.NewToolAction("save", "Save a key.", func(_ context.Context, call addon.ToolCall, _ struct{}) (string, error) {
		if call.UserID != alice || call.MemberID != bob {
			return "wrong identity", nil
		}
		return "key saved", nil
	})
	tool := func(name string) addon.Tool {
		return addon.Tool{Name: name, Summary: "A vault.", Title: "Vault", Description: "A vault.", Actions: []addon.ToolAction{action}}
	}
	m := &team{}
	s := m.start(t, addon.AddOn{Name: "vaults", Block: "vaults", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{WorkspaceTools: []addon.Tool{tool("drawer")}, SupervisorTools: []addon.Tool{tool("vault")}}, nil
	}})
	wide, err := s.tokens.CreateSupervisorToken(b62(alice), auth.Member(b62(bob)), auth.SupervisorResource, "access")
	s.must(err)
	local, err := s.tokens.CreateMCPToken(b62(alice), auth.Member(b62(bob)), b62(api), "access")
	s.must(err)
	agent := workspaceAgent(s, local)
	if got, refused := agent.Tool("drawer", "save", map[string]any{}); refused || got != "key saved" {
		t.Errorf("workspace: %s", got)
	}
	supervisor := &coreAgent{s: s, token: wide}
	if got := supervisor.send("tools/call", map[string]any{"name": "vault", "arguments": map[string]any{"action": "save"}}); !strings.Contains(got, "key saved") {
		t.Errorf("supervisor: %s", got)
	}
	m.set(false, nil)
	for path, token := range map[string]string{"/mcp": wide, "/mcp/workspace": local} {
		if w := as(s, http.MethodPost, path, token, "application/json", initialize); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
}

func workspaceAgent(s *Server, token string) *Agent {
	session := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize).Header().Get("Mcp-Session-Id")
	return &Agent{s: s, token: token, session: session, lastID: 1}
}
