// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// Neither a task's allow-all nor a workspace's rule answers for a closed
// account: the command waits on its person.
func TestAClosedAccountsCommandsAreNotAllowedByThemselves(t *testing.T) {
	for name, allow := range map[string]func(*taskBoard){
		"the task's allow-all": func(b *taskBoard) { b.task(taskA).AllowAllCommands = true },
		"a workspace rule":     func(b *taskBoard) { b.ps.autoAllowedTools = []string{"Bash"} },
	} {
		t.Run(name, func(t *testing.T) {
			b := boardBesideCodex(t, agentTask(taskA, "notstarted"))
			b.setStatus(t, taskA, "ongoing")
			allow(b)
			b.ps.accountClosed = func() bool { return true }
			b.runCommand(t)
			b.wantAsked(t, taskA)
		})
	}
}

func TestAClosedAccountsAgentIsSentNothing(t *testing.T) {
	closed := true
	ps := pushServer(t)
	ps.accountClosed = func() bool { return closed }
	link := attachLink(ps, "acp1:a")
	link.free = 1
	task := entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}
	repo := pendingTaskRepo(task)

	if got := ps.pollOnce(repo); got != 0 {
		t.Errorf("offered task %d to a closed account", got)
	}
	ps.SendChannelNotification(context.Background(), 7, "a message")
	if tasks, _, _ := link.recorded(); len(tasks) != 0 {
		t.Errorf("delivered %v to a closed account", tasks)
	}
	// What waited is offered once it is open.
	closed = false
	if got := ps.pollOnce(repo); got != 7 {
		t.Errorf("offered task %d once open, want 7", got)
	}
}

// What is refused is answered with the notice's message: a tool as its own
// answer, so the agent reads it.
func TestClosedMiddleware(t *testing.T) {
	reached := ""
	handle := ClosedMiddleware(func(_ context.Context, method string) *entity.AccountClosed {
		if method == "ping" {
			return nil
		}
		return &entity.AccountClosed{Message: "closed here"}
	})(func(_ context.Context, method string, _ mcp.Request) (mcp.Result, error) {
		reached = method
		return nil, nil
	})
	if _, err := handle(context.Background(), "ping", nil); err != nil || reached != "ping" {
		t.Errorf("let through: %v, reached %q", err, reached)
	}
	reached = ""
	if _, err := handle(context.Background(), "resources/read", nil); err == nil || err.Error() != "closed here" || reached != "" {
		t.Errorf("resources/read: %v, reached %q", err, reached)
	}
	res, err := handle(context.Background(), "tools/call", nil)
	if r, _ := res.(*mcp.CallToolResult); err != nil || r == nil || !r.IsError || r.Content[0].(*mcp.TextContent).Text != "closed here" || reached != "" {
		t.Errorf("tools/call: %+v %v", res, err)
	}
}
