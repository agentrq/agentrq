// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bytes"
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A switch asked of a connected agent, its model, its effort or its mode, is
// a person's choice for their own work: not audited.
func TestAudit_AgentOptionsAreNotAudited(t *testing.T) {
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-9")
	l := auditCapture(t)

	ps, _, _ := linkedEffortServer(t, "acp1:a")
	ps.HandleAgentModels(context.Background(), "acp1:a", agentlink.ModelsReport{
		SessionID: "s1", ConfigID: "model", CurrentModel: "m1", CanSet: true,
		Models: []agentlink.Model{{ID: "m1"}, {ID: "m2"}},
	})
	ps.HandleAgentEffort(context.Background(), "acp1:a", settableEffort)
	ps.HandleAgentMode(context.Background(), "acp1:a", cursorModes)

	if err := ps.SetAgentModel(ctx, "", "m2"); err != nil {
		t.Fatal(err)
	}
	if err := ps.SetAgentEffort(ctx, "", "low"); err != nil {
		t.Fatal(err)
	}
	if err := ps.SetAgentMode(ctx, "", "plan"); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(l.buf.Bytes(), []byte(`"audit":1`)) {
		t.Errorf("an agent option switch was audited: %s", l.buf.String())
	}
}
