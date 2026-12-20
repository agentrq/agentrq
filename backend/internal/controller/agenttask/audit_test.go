// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

func auditLines(t *testing.T) func() []map[string]any {
	t.Helper()
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	var buf bytes.Buffer
	log.Logger = zerolog.New(&buf)
	return func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}
}

func wantLine(t *testing.T, got []map[string]any, want map[string]any) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("%d audit lines, want 1: %v", len(got), got)
	}
	for k, v := range want {
		if got[0][k] != v {
			t.Errorf("%s = %v, want %v (line %v)", k, got[0][k], v, got[0])
		}
	}
}

// The agent's write is the MCP client's when ctx carries one, and otherwise
// still the agent's, for the workspace's owner; ids only.
func TestTheAgentsWritesAreAudited(t *testing.T) {
	lines := auditLines(t)
	e := newEnv(t, model.Workspace{})
	owner := monoflake.ID(memUser).String()
	mcp := audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: owner, IP: "203.0.113.5"})

	e.c.audited(mcp, audit.MessageCreate, 7).Msg("reply posted")
	wantLine(t, lines(), map[string]any{"action": "message.create", "actor": "agent", "request_source": "mcp", "ip": "203.0.113.5",
		"user_id": owner, "workspace_id": monoflake.ID(memParent).String(), "task_id": monoflake.ID(7).String()})

	e.c.audited(context.Background(), audit.TaskStatusUpdate, 7).Msg("task status changed")
	wantLine(t, lines(), map[string]any{"action": "task.status_update", "actor": "agent", "request_source": "internal", "user_id": owner})

	// Through a write: a plan deleted, and a tool call answered.
	e.repo.EXPECT().DeleteTaskPlan(gomock.Any(), int64(101), memParent, memUser).Return(nil)
	if err := e.c.Plans().Delete(mcp, 101); err != nil {
		t.Fatal(err)
	}
	wantLine(t, lines(), map[string]any{"action": "plan.delete", "task_id": monoflake.ID(101).String(), "request_source": "mcp"})

	e.repo.EXPECT().UpdateToolCallStatus(gomock.Any(), int64(55), "allowed", "secret output").Return(model.ToolCall{ID: 55, TaskID: 101}, nil)
	if err := e.c.AnswerToolCall(mcp, 55, "allowed", "secret output"); err != nil {
		t.Fatal(err)
	}
	got := lines()
	wantLine(t, got, map[string]any{"action": "tool_call.record", "tool_call_id": monoflake.ID(55).String(), "status": "allowed"})
	if b, _ := json.Marshal(got); bytes.Contains(b, []byte("secret output")) {
		t.Errorf("the tool's output reached the line: %s", b)
	}

	e.repo.EXPECT().UpdateToolCallStatus(gomock.Any(), int64(56), "allowed", "").Return(model.ToolCall{}, errRepo)
	_ = e.c.AnswerToolCall(mcp, 56, "allowed", "")
	if l := lines(); len(l) != 0 {
		t.Errorf("a failed write was audited: %v", l)
	}
}
