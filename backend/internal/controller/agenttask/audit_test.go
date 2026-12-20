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
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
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

	// Through a write: a plan deleted. A tool call answered is not audited:
	// an approval is the account's own control over its agent.
	e.repo.EXPECT().DeleteTaskPlan(gomock.Any(), int64(101), memParent, memUser).Return(nil)
	if err := e.c.Plans().Delete(mcp, 101); err != nil {
		t.Fatal(err)
	}
	wantLine(t, lines(), map[string]any{"action": "plan.delete", "task_id": monoflake.ID(101).String(), "request_source": "mcp"})

	e.repo.EXPECT().UpdateToolCallStatus(gomock.Any(), int64(55), "allowed", "secret output").Return(model.ToolCall{ID: 55, TaskID: 101}, nil)
	if err := e.c.AnswerToolCall(mcp, 55, "allowed", "secret output"); err != nil {
		t.Fatal(err)
	}
	if l := lines(); len(l) != 0 {
		t.Errorf("an answered tool call was audited: %v", l)
	}
}

// A task the agent creates says whether it runs commands without asking,
// which it takes from the workspace when the agent does not say.
func TestTheAgentsTaskNamesItsAllowAll(t *testing.T) {
	lines := auditLines(t)
	e := newEnv(t, model.Workspace{ID: memParent})
	ctx := context.Background()
	e.repo.EXPECT().SystemGetWorkspace(ctx, memParent).Return(model.Workspace{ID: memParent, AllowAllCommands: true}, nil)
	e.repo.EXPECT().CreateTask(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, m model.Task) (model.Task, error) {
		m.ID = 101
		return m, nil
	})
	if _, err := e.c.CreateTask(ctx, entity.Task{Assignee: "agent", Body: "Do it."}); err != nil {
		t.Fatal(err)
	}
	wantLine(t, lines(), map[string]any{"action": "task.create", "task_id": monoflake.ID(101).String(), "allow_all": true})
}
