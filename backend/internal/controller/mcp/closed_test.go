// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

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

// An approval held for an agent's next connection is not given while its
// account is closed, however the agent comes back, and is once it is open.
func TestAClosedAccountsHeldApprovalWaits(t *testing.T) {
	ctx := context.Background()
	c := newCards(t)
	attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	c.ps.DetachAgentLink(ctx, "one")
	if err := c.ps.SendPermissionVerdict(ctx, onCard(42, 701, "allow")); !errors.Is(err, ErrVerdictHeld) {
		t.Fatalf("answered %v, want it held", err)
	}
	closed := true
	c.ps.accountClosed = func() bool { return closed }
	two := attachLink(c.ps, "two")
	c.ask("two", bash("r", "ls"))
	c.ps.streamOpened(ctx, "two")
	wantSent(t, two)

	// Its stream stayed open: the next look for work gives it.
	closed = false
	c.ps.pollOnce(pendingTaskRepo(entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}))
	wantSent(t, two, "r=allow")
}

// Neither is one that may have been lost with a connection told again.
func TestAClosedAccountsLostApprovalIsNotReplayed(t *testing.T) {
	r := newWaitingRig(t)
	var closed atomic.Bool
	r.ps.accountClosed = closed.Load
	_, drop := answeredInto(t, r, true)
	time.Sleep(400 * time.Millisecond) // the ping is over
	drop()
	settle()
	r.ps.confirmTimeout = 5 * time.Second
	closed.Store(true)
	again, _ := r.connect(t, true)
	time.Sleep(500 * time.Millisecond)
	again.wantHeard(t)

	closed.Store(false)
	r.ps.pollOnce(pendingTaskRepo(entity.Task{ID: 7, Status: "notstarted", Assignee: "agent"}))
	again.wantHeard(t, "req-1=allow")
}

// What a native connection sends again is asked here: a closed account's allow
// becomes a no, and an open one's stands.
func TestAnAnswerSentAgainToAClosedAccountIsNoAllow(t *testing.T) {
	ctx := context.Background()
	for given, no := range map[string]string{"allow": "deny", "accept": "cancel"} {
		c := newCards(t)
		var closed bool
		c.ps.accountClosed = func() bool { return closed }
		v := &unheardVerdict{sessID: "l", requestID: "r", given: given}
		if no == "deny" {
			v.call = &permissionCall{}
		}
		c.ps.keepUnheard(v)
		if got, ok := c.ps.AnswerNow(ctx, "l", "r"); !ok || got != given {
			t.Errorf("open: %q %v", got, ok)
		}
		closed = true
		if got, ok := c.ps.AnswerNow(ctx, "l", "r"); !ok || got != no {
			t.Errorf("closed: %q %v, want %q", got, ok, no)
		}
	}
}

// An agent that leaves after a Stop refused its allow was not told yes.
func TestARequestLeftAfterAStopStaysRefused(t *testing.T) {
	c := newCards(t)
	v := &unheardVerdict{sessID: "l", requestID: "r", given: "allow", call: &permissionCall{}}
	c.ps.keepUnheard(v)
	c.ps.confirmingMu.Lock()
	v.behavior = "deny" // as refuseUnheard does, with the allow still written
	c.ps.confirmingMu.Unlock()
	c.ps.AgentLeftRequest(context.Background(), "l", "r")
	if v.wrote != "deny" || !v.refused() {
		t.Errorf("the agent is taken to have been told %q", v.wrote)
	}
}
