// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A switch asked of a connected agent is audited once delivered: the session
// and the option's id, and the person who asked, or the workspace's account
// when ctx names nobody.
func TestAudit_AgentOptions(t *testing.T) {
	ws := monoflake.ID(100).String()
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-9")
	l := auditCapture(t)

	ps, _, _ := linkedEffortServer(t, "acp1:a")
	ps.HandleAgentModels(context.Background(), "acp1:a", agentlink.ModelsReport{
		SessionID: "s1", ConfigID: "model", CurrentModel: "m1", CanSet: true,
		Models: []agentlink.Model{{ID: "m1"}, {ID: "m2"}},
	})
	ps.HandleAgentEffort(context.Background(), "acp1:a", settableEffort)
	ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)
	l.buf.Reset()

	if err := ps.SetAgentModel(ctx, "", "m2"); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentModelSet, auditBy(audit.ActorUser, audit.RequestSourceAPI, "user-9", map[string]any{
		"workspace_id": ws, "session_id": "acp1:a", "model": "m2",
	}))
	if err := ps.SetAgentEffort(ctx, "", "low"); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentEffortSet, auditBy(audit.ActorUser, audit.RequestSourceAPI, "user-9", map[string]any{
		"workspace_id": ws, "session_id": "acp1:a", "effort": "low",
	}))
	if err := ps.SetAgentMode(context.Background(), "", "plan"); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentModeSet, map[string]any{"user_id": "user-1", "workspace_id": ws, "session_id": "acp1:a", "mode": "plan"})
}
