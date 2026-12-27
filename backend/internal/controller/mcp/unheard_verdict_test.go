// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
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
		before   func(r *waitingRig, c *closing)
		again    []string
	}{
		"allowed":                  {behavior: "allow", dead: true, again: []string{"req-1=allow"}},
		"allowed always":           {behavior: "allow_always", dead: true, again: []string{"req-1=allow"}},
		"denied":                   {behavior: "deny", dead: true, again: []string{"req-1=deny"}},
		"heard before the cut":     {behavior: "allow"},
		"the task stopped since":   {behavior: "allow", dead: true, before: func(r *waitingRig, _ *closing) { r.ps.StopTask(ctx, 42) }, again: []string{"req-1=deny"}},
		"denied, then stopped":     {behavior: "deny", dead: true, before: func(r *waitingRig, _ *closing) { r.ps.StopTask(ctx, 42) }, again: []string{"req-1=deny"}},
		"another task stopped":     {behavior: "allow", dead: true, before: func(r *waitingRig, _ *closing) { r.ps.StopTask(ctx, 43) }, again: []string{"req-1=allow"}},
		"its id asks another now":  {behavior: "allow", dead: true, before: func(r *waitingRig, c *closing) { c.ask(r.session, inTask(bash("req-1", "rm -rf /"), 42)) }},
		"the task completed since": {behavior: "allow", dead: true, before: func(_ *waitingRig, c *closing) { c.close(42, "completed") }, again: []string{"req-1=deny"}},
		"rejected, then reopened": {behavior: "allow", dead: true, before: func(_ *waitingRig, c *closing) {
			c.close(42, "rejected")
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.closed, 42)
		}, again: []string{"req-1=deny"}},
		"the task gone since": {behavior: "allow", dead: true, before: func(_ *waitingRig, c *closing) {
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.msgs, 42)
		}, again: []string{"req-1=deny"}},
		"denied, then completed": {behavior: "deny", dead: true, before: func(_ *waitingRig, c *closing) { c.close(42, "completed") }, again: []string{"req-1=deny"}},
		"another request since":  {behavior: "allow", dead: true, before: func(r *waitingRig, c *closing) { c.ask(r.session, inTask(bash("req-2", "ls"), 42)) }, again: []string{"req-1=allow"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			cs := newClosing(t)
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
			r.ps.confirmTimeout = 5 * time.Second // this client answers, however loaded the machine

			second, drop := r.connect(t, true)
			second.wantHeard(t, c.again...)
			time.Sleep(150 * time.Millisecond)
			for deadline := time.Now().Add(5 * time.Second); r.ps.unheardLen() != 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%d answers still kept", r.ps.unheardLen())
				}
			}
			second.wantHeard(t, c.again...)
			drop()
			settle()
			third, _ := r.connect(t, true)
			time.Sleep(150 * time.Millisecond)
			third.wantHeard(t)
		})
	}
}

// kept reports whether the card of an answer says that it is kept for the agent.
func (c *cards) kept() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cardOf(c.msgs[42][0]).Held
}

// answeredInto asks and allows a command on r's session, whose client answers
// no ping when dead.
func answeredInto(t *testing.T, r *waitingRig, dead bool) (*closing, func()) {
	t.Helper()
	cs := newClosing(t)
	from := cs.ps
	r.ps.getTask, r.ps.reply, r.ps.updateMessageMetadata = from.getTask, from.reply, from.updateMessageMetadata
	r.ps.recordToolCall, r.ps.updateToolCallStatus, r.ps.idgen = from.recordToolCall, from.updateToolCallStatus, from.idgen
	cs.ps = r.ps
	first, drop := r.connect(t, true)
	time.Sleep(100 * time.Millisecond) // it has answered the opening ping
	cs.ask(r.session, inTask(bash("req-1", "ls"), 42))
	first.setAnswers(!dead)
	if err := r.ps.SendPermissionVerdict(context.Background(), entity.PermissionVerdict{TaskID: 42, CardID: cs.msgs[42][0].ID, RequestID: "req-1", Behavior: "allow"}); err != nil {
		t.Fatal(err)
	}
	return cs, drop
}

// The card says that its answer is kept while the client may not have it, and
// is what closing the task goes by.
func TestACardSaysThatItsAnswerIsKept(t *testing.T) {
	r := newWaitingRig(t)
	if cs, _ := answeredInto(t, r, false); cs.kept() {
		t.Error("kept, though the client has it")
	}

	r = newWaitingRig(t)
	cs, drop := answeredInto(t, r, true)
	if !cs.kept() {
		t.Fatal("not kept, though the client may not have it")
	}
	time.Sleep(400 * time.Millisecond) // the ping is over
	drop()
	settle()
	r.connect(t, true)
	for deadline := time.Now().Add(3 * time.Second); cs.kept(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still kept, though the client has it")
		}
	}
	cs.want(t, 42, "allow")

	// Had just as its card was written.
	call := &permissionCall{p: bash("req-1", "ls")}
	v := &unheardVerdict{taskID: 42, cardID: cs.msgs[42][0].ID, call: call, heard: make(chan struct{})}
	r.ps.unheard = []*unheardVerdict{v}
	if r.ps.awaitHeard(context.Background(), call) != v {
		t.Fatal("not to be kept")
	}
	_ = r.ps.patchMessage(context.Background(), 42, v.cardID, map[string]any{messageMetadataHeld: true})
	close(v.heard)
	if r.ps.keptOnCard(context.Background(), v); cs.kept() {
		t.Error("kept, though the client had it meanwhile")
	}
	// Stopped as its card was about to be written.
	v = &unheardVerdict{taskID: 42, cardID: 1, call: call, heard: make(chan struct{})}
	r.ps.unheard = []*unheardVerdict{v}
	time.AfterFunc(heardAtOnce/5, func() { r.ps.forgetVerdicts(func(*unheardVerdict) bool { return true }) })
	if r.ps.awaitHeard(context.Background(), call) != nil {
		t.Error("kept, though nobody waits for it")
	}
}

// What closes an answer is its card, and its task only for one that a rule
// gave without a card: a request may be asked on a closed task, and allowed.
func TestWhatClosesAnAnswer(t *testing.T) {
	refused := entity.Message{ID: 7, MetadataJSON: []byte(`{"type":"permission_request","status":"deny","taskClosed":"completed"}`)}
	kept := entity.Message{ID: 7, MetadataJSON: []byte(`{"type":"permission_request","status":"allow","heldForAgent":true}`)}
	for name, c := range map[string]struct {
		card   int64
		task   entity.Task
		closed bool
	}{
		"its card refused":               {7, entity.Task{Status: "ongoing", Messages: []entity.Message{refused}}, true},
		"another's card refused":         {8, entity.Task{Status: "ongoing", Messages: []entity.Message{refused}}, false},
		"asked after the task completed": {7, entity.Task{Status: "completed", Messages: []entity.Message{kept}}, false},
		"no card, a closed task":         {0, entity.Task{Status: "completed"}, true},
		"no card, an open task":          {0, entity.Task{Status: "ongoing"}, false},
	} {
		if got := (&unheardVerdict{cardID: c.card}).closedIn(c.task); got != c.closed {
			t.Errorf("%s: %v, want %v", name, got, c.closed)
		}
	}
}

// An allow that a Stop turned into a no says so on its card, once it is told.
func TestAStoppedAllowIsDeniedOnItsCard(t *testing.T) {
	r := newWaitingRig(t)
	cs, drop := answeredInto(t, r, true)
	time.Sleep(400 * time.Millisecond) // the ping is over
	r.ps.StopTask(context.Background(), 42)
	drop()
	settle()
	c, _ := r.connect(t, true)
	c.wantHeard(t, "req-1=deny")
	for deadline := time.Now().Add(3 * time.Second); cs.kept(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still kept, though the client has it")
		}
	}
	cs.want(t, 42, "deny")
	if rows := cs.rowStatuses(); rows != "denied" {
		t.Errorf("its tool call says %q", rows)
	}
}

// One whose task was moved is cancelled, as the move says it.
func TestAMovedTasksAllowIsCancelledOnItsCard(t *testing.T) {
	r := newWaitingRig(t)
	cs, drop := answeredInto(t, r, true)
	time.Sleep(400 * time.Millisecond) // the ping is over
	cs.moved(42)
	drop()
	settle()
	r.ps.confirmTimeout = 5 * time.Second
	c, _ := r.connect(t, true)
	c.wantHeard(t, "req-1=deny")
	for deadline := time.Now().Add(5 * time.Second); cs.kept(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still kept, though the client has it")
		}
	}
	cs.want(t, 42, "cancelled")
	if rows := cs.rowStatuses(); rows != "cancelled" {
		t.Errorf("its tool call says %q", rows)
	}
}

// A client that says it has an allow after a Stop has the allow.
func TestAnAllowHeardAsItIsStopped(t *testing.T) {
	r := newWaitingRig(t)
	cs, _ := answeredInto(t, r, true)
	r.ps.confirmingMu.Lock()
	v := r.ps.unheard[0]
	r.ps.confirmingMu.Unlock()
	r.ps.StopTask(context.Background(), 42)
	r.ps.hears(context.Background(), v)
	cs.want(t, 42, "allow")
	if cs.kept() {
		t.Error("still kept")
	}
}

// An answer heard on the session that asked again is heard: the one it left
// is told nothing more, and the card is not kept.
func TestAnAnswerHeardOnAnotherSession(t *testing.T) {
	r := newWaitingRig(t)
	cs, _ := answeredInto(t, r, true)
	card := cs.msgs[42][0].ID
	_ = r.ps.patchMessage(context.Background(), 42, card, map[string]any{messageMetadataHeld: true})
	call := &permissionCall{p: bash("req-1", "ls")}
	left := &unheardVerdict{sessID: "one", taskID: 42, cardID: card, call: call, held: true, heard: make(chan struct{})}
	now := &unheardVerdict{sessID: "two", taskID: 42, cardID: card, call: call, heard: make(chan struct{})}
	other := &unheardVerdict{sessID: "one", taskID: 42, call: &permissionCall{}, heard: make(chan struct{})}
	r.ps.unheard = []*unheardVerdict{left, now, other}
	r.ps.hears(context.Background(), now)
	r.ps.hears(context.Background(), left)  // its own ping, answered late
	r.ps.hears(context.Background(), other) // it has no card
	if n := r.ps.unheardLen(); n != 0 || cs.kept() {
		t.Errorf("%d answers still kept, on the card too: %v", n, cs.kept())
	}
}

// An allow whose task cannot be read is not told, and waits for the next stream.
func TestAnAllowWhoseTaskCannotBeRead(t *testing.T) {
	r := newWaitingRig(t)
	cs, drop := answeredInto(t, r, true)
	time.Sleep(400 * time.Millisecond) // the ping is over
	drop()
	settle()
	fail := func(err error) {
		cs.mu.Lock()
		defer cs.mu.Unlock()
		cs.readErr = err
	}
	fail(errors.New("down"))
	second, drop := r.connect(t, true)
	time.Sleep(150 * time.Millisecond)
	second.wantHeard(t)
	drop()
	settle()
	fail(nil)
	third, _ := r.connect(t, true)
	third.wantHeard(t, "req-1=allow")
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
