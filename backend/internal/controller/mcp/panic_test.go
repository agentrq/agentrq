// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// A tool that panics, here having no task store to read, fails that call and
// leaves the session answering.
func TestAPanicInAToolFailsThatCallAlone(t *testing.T) {
	cs := connectWorkspace(t)
	call := func(action string) (*mcp.CallToolResult, error) {
		return cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "task",
			Arguments: map[string]any{"action": action, "payload": map[string]any{"taskId": "1"}}})
	}
	recoverytest.Want(t, "mcp: tools/call", func() {
		if _, err := call("get"); err == nil || !strings.Contains(err.Error(), recovery.ErrPanicked.Error()) {
			t.Errorf("get = %v", err)
		}
	})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "task", Arguments: map[string]any{"action": "help"}})
	if err != nil || res.IsError {
		t.Errorf("help = %+v, %v", res, err)
	}
}

func TestAPanicInAPingOrAPollIsRecovered(t *testing.T) {
	ps := &WorkspaceServer{}
	recoverytest.Want(t, "mcp: pinging sessions", func() { ps.pingSessions(0, sessionPingTimeout) })
	// Twice: the poll's lock is free again.
	for range 2 {
		recoverytest.Want(t, "mcp: offering the next task", func() { ps.pollOnce(nil) })
	}
}

func TestAPanicAllowingAToolLeavesTheListUnlocked(t *testing.T) {
	ps := &WorkspaceServer{}
	ps.allowTool = func(context.Context, string) ([]string, error) { panic("boom") }
	recoverytest.Want(t, "test", func() {
		defer recovery.Log("test")
		ps.allowAlways(context.Background(), &permissionCall{answer: entity.PermissionVerdict{Behavior: "allow_always"}, p: agentlink.PermissionRequest{RequestID: "r", ToolName: "Read"}})
	})
	if ps.autoAllows("Read", "") {
		t.Error("a rule that was not stored is allowed")
	}
}
