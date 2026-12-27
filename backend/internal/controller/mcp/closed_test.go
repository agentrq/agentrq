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

func TestClosedMiddlewareKeepsOnlyTheConnection(t *testing.T) {
	closed := true
	reached := ""
	handle := ClosedMiddleware(func(context.Context) bool { return closed }, "closed here")(
		func(_ context.Context, method string, _ mcp.Request) (mcp.Result, error) {
			reached = method
			return nil, nil
		})
	call := func(method string) (mcp.Result, error) {
		reached = ""
		return handle(context.Background(), method, nil)
	}
	for _, method := range []string{
		"initialize", "server/discover", "ping", "tools/list", "prompts/list", "logging/setLevel", "resources/unsubscribe",
		"notifications/initialized", "notifications/claude/channel/permission_request",
	} {
		if _, err := call(method); err != nil || reached != method {
			t.Errorf("%s: %v", method, err)
		}
	}
	for _, method := range []string{
		"resources/list", "resources/read", "resources/templates/list", "resources/subscribe",
		"subscriptions/listen", "prompts/get", "completion/complete", "something/new",
	} {
		if _, err := call(method); err == nil || err.Error() != "closed here" || reached != "" {
			t.Errorf("%s: %v, reached %q", method, err, reached)
		}
	}
	res, err := call("tools/call")
	if r, _ := res.(*mcp.CallToolResult); err != nil || r == nil || !r.IsError || r.Content[0].(*mcp.TextContent).Text != "closed here" || reached != "" {
		t.Errorf("tools/call: %+v %v", res, err)
	}
	closed = false
	if _, err := call("tools/call"); err != nil || reached != "tools/call" {
		t.Errorf("open again: %v", err)
	}
}
