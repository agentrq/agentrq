// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/recovery/recoverytest"
)

// askCutShort is a request whose handling a panic ends, as the server's
// handlers recover it.
func (c *cards) askCutShort(t *testing.T, session string, p agentlink.PermissionRequest) {
	t.Helper()
	recoverytest.Want(t, "test: asking", func() {
		defer recovery.Log("test: asking")
		c.ask(session, p)
	})
}

// wantFree fails when a call of ps is still held: every answer for its task
// would wait on it.
func wantFree(t *testing.T, ps *WorkspaceServer) {
	t.Helper()
	gone := make(chan struct{})
	close(gone)
	for _, call := range ps.callsWhere(func(*permissionCall) bool { return true }) {
		if !call.lock(gone) {
			t.Fatalf("request %s is still held", call.p.RequestID)
		}
		call.unlock()
	}
}

// Nobody was shown the request, so its agent is told no rather than left
// waiting, and the next one is asked as ever.
func TestAPanicPostingACardRefusesTheRequest(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.posting = func() { c.posting = nil; panic("boom") }

	c.askCutShort(t, "one", bash("r", "ls"))
	wantFree(t, c.ps)
	wantSent(t, one, "r=deny")
	if calls := callsNamed(c.ps, "r"); len(calls) != 0 {
		t.Errorf("%d calls are left open", len(calls))
	}

	c.ask("one", bash("s", "ls"))
	if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=deny", "s=allow")
}

// The card was stored before the panic: the person answers on it, and the
// answer reaches the agent.
func TestAPanicAfterACardIsStoredLeavesItAnswerable(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	post := c.ps.reply
	c.ps.reply = func(ctx context.Context, chatID, text string, files []entity.Attachment, metadata any) (int64, error) {
		_, _ = post(ctx, chatID, text, files, metadata)
		panic("boom")
	}

	c.askCutShort(t, "one", bash("r", "ls"))
	wantFree(t, c.ps)
	wantSent(t, one)
	if err := c.ps.SendPermissionVerdict(context.Background(), onCard(42, 701, "allow")); err != nil {
		t.Fatal(err)
	}
	wantSent(t, one, "r=allow")
	c.want(t, 42, "allow")
}

// A kept answer is given as a stream opens; a panic then leaves the call free
// for the next one.
func TestAPanicAsAStreamOpensLeavesTheCallFree(t *testing.T) {
	c := newCards(t)
	one := attachLink(c.ps, "one")
	c.ask("one", bash("r", "ls"))
	call := callNamed(c.ps, "r")
	call.answer = entity.PermissionVerdict{Behavior: "deny"}
	mark := c.ps.updateMessageMetadata
	c.ps.updateMessageMetadata = func(context.Context, int64, int64, any) error { panic("boom") }

	recoverytest.Want(t, "test: opening", func() {
		defer recovery.Log("test: opening")
		c.ps.streamOpened(context.Background(), "one")
	})
	wantFree(t, c.ps)

	c.ps.updateMessageMetadata = mark
	c.ps.streamOpened(context.Background(), "one")
	c.want(t, 42, "deny")
	wantSent(t, one, "r=deny", "r=deny")
}

type panickingLink struct{ *fakeLink }

func (panickingLink) DeliverVerdict(context.Context, agentlink.PermissionRequest, string) bool {
	panic("boom")
}

// A rule's verdict is told on a goroutine of its own.
func TestAPanicTellingAnAutomaticVerdictEndsNothingElse(t *testing.T) {
	c := newCards(t, "Bash")
	c.ps.AttachAgentLink(panickingLink{&fakeLink{id: "one"}})

	recoverytest.Want(t, "mcp: automatic verdict", func() { c.ask("one", bash("r", "ls")) })
	// The goroutine's own release runs before its report.
	wantFree(t, c.ps)
}
