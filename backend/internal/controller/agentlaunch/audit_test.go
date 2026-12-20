// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlaunch

import (
	"context"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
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
	l.only(t, audit.AgentLaunch, by(map[string]any{"workspace_id": workspace1, "machine_id": machine5, "session_id": session9, "kind": "claude-code"}))

	crud.active = runningClaude()
	if _, err := ln.Stop(ctx, StopRequest{UserID: "user-1", WorkspaceID: workspace1}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentStop, by(map[string]any{"machine_id": machine5, "session_id": monoflake.ID(77).String()}))
}

// With no client on ctx the account is named from the request.
func TestAudit_LaunchWithNoClient(t *testing.T) {
	l := auditCapture(t)
	ln, _, _ := launcher()
	if _, err := ln.Launch(context.Background(), request("claude-code")); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentLaunch, map[string]any{"user_id": "user-1", "actor": audit.ActorSystem, "session_id": session9})
}

func TestAudit_ClaudeOption(t *testing.T) {
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-1")
	for _, tc := range []struct {
		rq   ClaudeOptionRequest
		want audit.Action
	}{
		{ClaudeOptionRequest{UserID: "user-1", WorkspaceID: workspace1, Model: "sonnet"}, audit.AgentModelSet},
		{ClaudeOptionRequest{UserID: "user-1", WorkspaceID: workspace1, Effort: "low"}, audit.AgentEffortSet},
	} {
		l := auditCapture(t)
		ln, crud, _ := launcher()
		crud.active = runningClaude()
		if _, err := ln.SetClaudeOption(ctx, tc.rq); err != nil {
			t.Fatal(err)
		}
		l.only(t, tc.want, auditBy(audit.ActorUser, audit.RequestSourceAPI, "user-1", map[string]any{
			"workspace_id": workspace1, "session_id": monoflake.ID(77).String(), "model": tc.rq.Model, "effort": tc.rq.Effort,
		}))
	}
}

func TestAudit_SignIn(t *testing.T) {
	l := auditCapture(t)
	ln, _, _ := signInLauncher(nil)
	ctx := auditCtx(audit.ActorUser, audit.RequestSourceAPI, "user-1")
	if _, err := ln.SignIn(ctx, SignInRequest{UserID: "user-1", WorkspaceID: workspace1, MachineID: machine5, Agent: "antigravity-acp", Way: "terminal-login"}); err != nil {
		t.Fatal(err)
	}
	l.only(t, audit.AgentSignIn, auditBy(audit.ActorUser, audit.RequestSourceAPI, "user-1", map[string]any{
		"workspace_id": workspace1, "machine_id": machine5, "session_id": session9, "agent": "antigravity-acp", "way": nil,
	}))
}
