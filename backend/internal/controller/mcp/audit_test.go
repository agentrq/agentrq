// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// auditLog sends zlog to a buffer for the test; lines reads back the audit
// lines of one action.
type auditLog struct{ buf *bytes.Buffer }

func captureAudit(t *testing.T) auditLog {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	buf := &bytes.Buffer{}
	log.Logger = zerolog.New(buf)
	return auditLog{buf: buf}
}

func (l auditLog) lines(action audit.Action) []map[string]any {
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(l.buf.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil && m["audit"] == float64(1) && m["action"] == string(action) {
			out = append(out, m)
		}
	}
	return out
}

// none checks that nothing wrote an audit line.
func (l auditLog) none(t *testing.T) {
	t.Helper()
	if bytes.Contains(l.buf.Bytes(), []byte(`"audit":1`)) {
		t.Errorf("wrote an audit line: %s", l.buf)
	}
}

func (l auditLog) want(t *testing.T, action audit.Action, want map[string]any) {
	t.Helper()
	got := l.lines(action)
	if len(got) != 1 {
		t.Fatalf("%d %s lines, want 1: %s", len(got), action, l.buf)
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s: %s = %v, want %v (line %v)", action, k, got[0][k], v, got[0])
		}
	}
}

var (
	auditUser = audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: "0owner", IP: "203.0.113.9"}
	task42    = monoflake.ID(42).String()
	ws100     = monoflake.ID(100).String()
)

// Answering a tool call is not audited, whoever answers: an approval is the
// account's own control over its agent, not a security event of the
// service's. Only "always" writes a line, for the workspace's new rule, by
// the tool's name, never the rule itself, which carries the command.
func TestAnApprovalIsNotAudited(t *testing.T) {
	ctx := audit.ContextWithClient(context.Background(), auditUser)

	t.Run("an extension's", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		sessID := connectedServer(t, ps, "agent")
		ps.permissionRequests["req-x"] = sessID
		ps.requestTaskIDs["req-x"] = 42
		if err := ps.SendPermissionVerdictFrom(ctx, 42, "req-x", "deny", "guardrail"); err != nil {
			t.Fatal(err)
		}
		l.none(t)
	})

	t.Run("a person's, always: only the rule", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		ss := namedSession(t, ps, "session-always")
		ps.updateAutoAllowed = func(context.Context, []string) error { return nil }
		ps.permissionRequests["req-a"] = ss.ID()
		ps.requestTools["req-a"] = "Bash"
		ps.requestParams["req-a"] = &agentlink.PermissionRequest{RequestID: "req-a", ToolName: "Bash", InputPreview: `{"command":"go test ./..."}`}
		if err := ps.SendPermissionVerdict(ctx, 42, "req-a", "allow_always"); err != nil {
			t.Fatal(err)
		}
		l.want(t, audit.AutoAllowedToolsSet, map[string]any{"actor": "user", "task_id": task42, "permission_request_id": "req-a", "tool": "Bash"})
		if n := bytes.Count(l.buf.Bytes(), []byte(`"audit":1`)); n != 1 {
			t.Errorf("%d audit lines, want the rule's alone: %s", n, l.buf)
		}
		if bytes.Contains(l.buf.Bytes(), []byte("go test")) {
			t.Errorf("the command reached the log: %s", l.buf)
		}
	})

	t.Run("a rule's", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		ss := namedSession(t, ps, "session-rule")
		ps.permissionRequests["req-r"] = ss.ID()
		if err := ps.sendVerdict(context.Background(), 42, "req-r", "allow", verdictAutomatic, ""); err != nil {
			t.Fatal(err)
		}
		l.none(t)
	})
}

// A stop is audited when it did something: an agent asked to stop, or the
// approvals it waits on refused.
func TestAStopIsAudited(t *testing.T) {
	ctx := audit.ContextWithClient(context.Background(), auditUser)

	t.Run("an agent asked", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		ps.AttachAgentLink(&fakeLink{id: "acp1:a", hasTask: map[int64]bool{42: true}})
		ps.SendCancelNotification(ctx, 42)
		l.want(t, audit.TaskStop, map[string]any{"actor": "user", "request_source": "api", "task_id": task42, "sessions": float64(1)})
	})

	t.Run("its approvals refused", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		sessID := connectedServer(t, ps, "claude-code")
		ps.permissionRequests["req-1"] = sessID
		ps.requestTaskIDs["req-1"] = 42
		ps.SendCancelNotification(ctx, 42)
		l.want(t, audit.TaskStop, map[string]any{"task_id": task42, "approvals_denied": float64(1)})
	})

	t.Run("nothing to stop", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		ps.SendCancelNotification(ctx, 42)
		if got := l.lines(audit.TaskStop); len(got) != 0 {
			t.Errorf("a stop that did nothing was audited: %v", got)
		}
	})
}

// An agent asking for a tool is not audited, from a gateway's notification
// or a native link: it is the agent's work, and the card keeps it.
func TestAPermissionRequestIsNotAudited(t *testing.T) {
	agentCtx := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: "0owner"})

	t.Run("a gateway's", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		sessionID := connectedServer(t, ps, "claude-code")
		var sess *mcp.ServerSession
		for s := range ps.mcpServer.Sessions() {
			if s.ID() == sessionID {
				sess = s
			}
		}
		req := &mcp.ServerRequest[*permissionRequestParams]{Session: sess, Params: &permissionRequestParams{
			LoggingMessageParams: &mcp.LoggingMessageParams{},
			body:                 agentlink.PermissionRequest{RequestID: "req-mw", TaskID: task42, ToolName: "Bash", InputPreview: `{"command":"rm -rf x"}`},
		}}
		next := func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, nil }
		if _, err := ps.notificationMiddleware(next)(agentCtx, "notifications/claude/channel/permission_request", req); err != nil {
			t.Fatal(err)
		}
		l.none(t)
	})

	t.Run("a native link's", func(t *testing.T) {
		l := captureAudit(t)
		replies := 0
		ps := permissionServer(t, &replies)
		ps.userID = "0owner"
		ps.HandlePermissionRequest(context.Background(), "acp1:a", agentlink.PermissionRequest{
			RequestID: "acp1:a:s1:t1", TaskID: task42, ToolName: "Bash", Description: "Bash", InputPreview: "{}",
		})
		l.none(t)
	})
}
