// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
)

// An agent has its second task wait on its first: the queue gives the first
// alone, and the second once the first is completed.
func TestAnAgentIsGivenATaskOnceItsBlockerIsCompleted(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	call := func(action string, payload map[string]any) string {
		t.Helper()
		text, refused := env.agent.tool("task", action, payload)
		if refused {
			t.Fatalf("%s was refused: %s", action, text)
		}
		return text
	}
	// Made first, the waiting one is the queue's oldest.
	second := monoflake.ID(env.create(t, map[string]any{"title": "Second", "body": "after the first"})).String()
	first := monoflake.ID(env.create(t, map[string]any{"title": "First", "body": "go"})).String()
	third := monoflake.ID(env.create(t, map[string]any{"title": "Third", "body": "after the second", "blockerTaskIds": []string{second}})).String()

	if got, want := call("updateBlockerTaskIds", map[string]any{"taskId": second, "addTaskIds": []string{first}}), "task "+second+" waits on: "+first+" (notstarted)"; got != want {
		t.Errorf("answered %q, want %q", got, want)
	}
	if got := call("get", map[string]any{"taskId": third}); !strings.Contains(got, "\nStatus: notstarted\nWaiting on: "+second+" (notstarted)\n") {
		t.Errorf("the third reads %q", got)
	}
	for _, next := range []string{first, second, third} {
		if got := call("get", map[string]any{}); !strings.Contains(got, next) || !strings.Contains(got, "Next assigned task") {
			t.Fatalf("the queue gave %q, want %s", got, next)
		}
		call("updateStatus", map[string]any{"taskId": next, "status": "ongoing"})
		if got := call("get", map[string]any{}); got != "no pending tasks exist" {
			t.Errorf("while %s is ongoing the queue gives %q", next, got)
		}
		if text, refused := env.agent.tool("task", "updateBlockerTaskIds", map[string]any{"taskId": next, "removeTaskIds": []string{first}}); !refused || !strings.Contains(text, "this one is ongoing") {
			t.Errorf("a started task's blockers: %q (refused %v)", text, refused)
		}
		call("updateStatus", map[string]any{"taskId": next, "status": "completed"})
	}
}

// An agent names only its own workspace's tasks, and may let go of any.
func TestAnAgentAddsNoOtherWorkspacesBlocker(t *testing.T) {
	env := newPinEnv(t, "claude-code")
	mine, other := env.create(t, map[string]any{"title": "Mine", "body": "b"}), env.otherWorkspaceTask(t)
	id, elsewhere := monoflake.ID(mine).String(), monoflake.ID(other).String()
	refusal := "task " + elsewhere + " is not in this workspace"
	for action, payload := range map[string]map[string]any{
		"create":               {"title": "t", "body": "b", "blockerTaskIds": []string{elsewhere}},
		"updateBlockerTaskIds": {"taskId": id, "addTaskIds": []string{elsewhere}},
	} {
		if text, refused := env.agent.tool("task", action, payload); !refused || !strings.HasSuffix(text, refusal) {
			t.Errorf("%s answered %q (refused %v), want %q", action, text, refused, refusal)
		}
	}
	if text, refused := env.agent.tool("task", "create", map[string]any{"title": "t", "body": "b", "blockerTaskIds": []string{"!"}}); !refused || text != "invalid id in blockerTaskIds" {
		t.Errorf("a bad id answered %q (refused %v)", text, refused)
	}
	row, err := env.repo.GetTaskRow(t.Context(), pinWorkspaceID, mine, pinUserID)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.repo.ChangeTaskBlockers(t.Context(), row, []int64{other}, nil, 20); err != nil {
		t.Fatal(err)
	}
	if text, refused := env.agent.tool("task", "get", map[string]any{"taskId": id}); refused || !strings.Contains(text, "Waiting on: "+elsewhere+" (notstarted)") || strings.Contains(text, "Elsewhere") {
		t.Errorf("reads %q, want the other task's id and not its title", text)
	}
	if text, refused := env.agent.tool("task", "updateBlockerTaskIds", map[string]any{"taskId": id, "removeTaskIds": []string{elsewhere}}); refused || text != "task "+id+" waits on no task" {
		t.Errorf("letting go answered %q (refused %v)", text, refused)
	}
}
