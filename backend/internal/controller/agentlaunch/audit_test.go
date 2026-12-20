// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/daemon/wire"
)

func TestAudit_LaunchAndStop(t *testing.T) {
	l := auditCapture(t)
	ctx := auditCtx(audit.ActorAgent, audit.RequestSourceCoreMCP, "user-1")
	by := func(more map[string]any) map[string]any {
		return auditBy(audit.ActorAgent, audit.RequestSourceCoreMCP, "user-1", more)
	}

	ln, crud, _ := launcher()
	if _, err := ln.Launch(ctx, request("claude-code")); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.MachineTerminalStart, by(map[string]any{"workspace_id": workspace1, "machine_id": machine5, "session_id": session9, "kind": "claude-code"}))

	crud.active = runningClaude()
	if _, err := ln.Stop(ctx, StopRequest{UserID: "user-1", WorkspaceID: workspace1}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.MachineTerminalStop, by(map[string]any{"machine_id": machine5, "session_id": monoflake.ID(77).String()}))
}

// With no client on ctx the account is named from the request.
func TestAudit_LaunchWithNoClient(t *testing.T) {
	l := auditCapture(t)
	ln, _, _ := launcher()
	if _, err := ln.Launch(context.Background(), request("claude-code")); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.MachineTerminalStart, map[string]any{"user_id": "user-1", "actor": audit.ActorSystem, "session_id": session9})
}

// Switching Claude Code's model or effort is a preference: not audited.
func TestAudit_ClaudeOptionIsNotAudited(t *testing.T) {
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-1")
	for _, rq := range []ClaudeOptionRequest{
		{UserID: "user-1", WorkspaceID: workspace1, Model: "sonnet"},
		{UserID: "user-1", WorkspaceID: workspace1, Effort: "low"},
	} {
		l := auditCapture(t)
		ln, crud, _ := launcher()
		crud.active = runningClaude()
		if _, err := ln.SetClaudeOption(ctx, rq); err != nil {
			t.Fatal(err)
		}
		l.none(t)
	}
}

func TestAudit_SignIn(t *testing.T) {
	l := auditCapture(t)
	ln, _, _ := signInLauncher(nil)
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-1")
	if _, err := ln.SignIn(ctx, SignInRequest{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "antigravity-acp", Way: "terminal-login"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.MachineAgentSignIn, auditBy(audit.ActorUser, audit.RequestSourceAPI, "user-1", map[string]any{
		"workspace_id": workspace1, "machine_id": machine5, "session_id": session9, "agent": "antigravity-acp", "way": nil,
	}))
}

// A key saved on a machine, or taken off it, is audited as such, without the
// key.
func TestAudit_AgentKeySaveAndDelete(t *testing.T) {
	for _, tc := range []struct {
		key  string
		want audit.Action
	}{{"sk-secret", audit.MachineAgentKeySave}, {"", audit.MachineAgentKeyDelete}} {
		l := auditCapture(t)
		ln, _, _ := signInLauncher(signInReply(wire.AgentSignIn{Agent: "codex-acp", Listed: true}))
		if _, err := ln.SaveAgentKey(context.Background(), SaveAgentKeyRequest{UserID: "user-1", MachineID: machine5, Agent: "codex-acp", Way: "api-key", Key: tc.key}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(l.buf.String(), "sk-secret") {
			t.Error("the key reached the log")
		}
		l.only(t, tc.want, map[string]any{"user_id": "user-1", "machine_id": machine5, "agent": "codex-acp", "way": "api-key"})
	}
}
