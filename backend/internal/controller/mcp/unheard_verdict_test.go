// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func (c *client) wantHeard(t *testing.T, want ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.mu.Lock()
		got := slices.Clone(c.heard)
		c.mu.Unlock()
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("heard %q, want %q", got, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (c *client) setAnswers(answers bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers = answers
}

func (ps *WorkspaceServer) unheardLen() int {
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	return len(ps.unheard)
}

// An answer written into a connection that was already dead reaches the agent
// on its next one, once, and only while its request is open.
func TestAnAnswerLostWithTheConnection(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		behavior string
		dead     bool // the client no longer answers as it is written
		before   func(r *waitingRig, c *cards)
		again    []string
	}{
		"allowed":                 {behavior: "allow", dead: true, again: []string{"req-1=allow"}},
		"allowed always":          {behavior: "allow_always", dead: true, again: []string{"req-1=allow"}},
		"denied":                  {behavior: "deny", dead: true, again: []string{"req-1=deny"}},
		"heard before the cut":    {behavior: "allow"},
		"the task stopped since":  {behavior: "allow", dead: true, before: func(r *waitingRig, _ *cards) { r.ps.StopTask(ctx, 42) }},
		"another task stopped":    {behavior: "allow", dead: true, before: func(r *waitingRig, _ *cards) { r.ps.StopTask(ctx, 43) }, again: []string{"req-1=allow"}},
		"its id asks another now": {behavior: "allow", dead: true, before: func(r *waitingRig, c *cards) { c.ask(r.session, inTask(bash("req-1", "rm -rf /"), 42)) }},
		"another request since":   {behavior: "allow", dead: true, before: func(r *waitingRig, c *cards) { c.ask(r.session, inTask(bash("req-2", "ls"), 42)) }, again: []string{"req-1=allow"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			cs := newCards(t)
			ps := cs.ps
			r.ps.getTask, r.ps.reply, r.ps.updateMessageMetadata = ps.getTask, ps.reply, ps.updateMessageMetadata
			r.ps.recordToolCall, r.ps.updateToolCallStatus, r.ps.idgen = ps.recordToolCall, ps.updateToolCallStatus, ps.idgen
			cs.ps = r.ps

			first, drop := r.connect(t, true)
			time.Sleep(100 * time.Millisecond) // it has answered the opening ping
			cs.ask(r.session, inTask(bash("req-1", "ls"), 42))
			first.setAnswers(!c.dead)
			card := cs.msgs[42][0].ID
			if err := r.ps.SendPermissionVerdict(ctx, entity.PermissionVerdict{TaskID: 42, CardID: card, RequestID: "req-1", Behavior: c.behavior}); err != nil {
				t.Fatal(err)
			}
			first.wantHeard(t, "req-1="+verdictFor(c.behavior)) // which a dead one would not
			time.Sleep(400 * time.Millisecond)                  // the ping is over
			if c.before != nil {
				c.before(r, cs)
			}
			drop()
			settle()

			second, drop := r.connect(t, true)
			second.wantHeard(t, c.again...)
			time.Sleep(150 * time.Millisecond)
			second.wantHeard(t, c.again...)
			if n := r.ps.unheardLen(); n != 0 {
				t.Errorf("%d answers still kept", n)
			}
			drop()
			settle()
			third, _ := r.connect(t, true)
			time.Sleep(150 * time.Millisecond)
			third.wantHeard(t)
		})
	}
}

// A client that never answers pings is taken to have what was written to it,
// one that cannot be written to keeps its call, and one never seen again does
// not fill the memory.
func TestWhatIsKeptOfAnswers(t *testing.T) {
	ctx := context.Background()
	r := newWaitingRig(t)
	call := &permissionCall{p: bash("req-1", "ls"), taskID: 42}
	if r.ps.tellVerdict(ctx, r.session, call, "allow") || r.ps.unheardLen() != 0 {
		t.Error("written with no stream open")
	}
	if r.ps.tellVerdict(ctx, "gone", call, "allow") {
		t.Error("written to no session")
	}
	r.ps.tellUnheard(ctx, "gone")
	c, _ := r.connect(t, false)
	time.Sleep(50 * time.Millisecond)
	for range maxUnheardVerdicts + 5 {
		if !r.ps.tellVerdict(ctx, r.session, call, "allow") {
			t.Fatal("not written")
		}
	}
	if n := r.ps.unheardLen(); n != maxUnheardVerdicts {
		t.Errorf("%d kept, want %d", n, maxUnheardVerdicts)
	}
	deadline := time.Now().Add(5 * time.Second)
	for r.ps.unheardLen() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := r.ps.unheardLen(); n != 0 {
		t.Errorf("%d kept for a client that never answers a ping", n)
	}
	c.setAnswers(true)
	if (&WorkspaceServer{}).mcpSession("x") != nil {
		t.Error("a session of no server")
	}
}
