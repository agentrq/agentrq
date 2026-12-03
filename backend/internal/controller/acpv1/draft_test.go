// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// withStreamed counts the turns the engine says it streamed.
func withStreamed(n *atomic.Int32) agentOpts {
	return agentOpts{deps: func(d *EngineDeps) {
		d.OnStreamed = func(context.Context, int64, string) { n.Add(1) }
	}}
}

// draftTurn is midTurn, keeping the prompt to answer.
func draftTurn(t *testing.T, o agentOpts) (*recorder, *agent, agentlink.Link, rpcMessage) {
	t.Helper()
	rec := &recorder{}
	a := startAgentWith(t, rec, o)
	l := a.readyAsking(rec)
	l.DeliverTask(context.Background(), 42, "go")
	return rec, a, l, a.expect("session/prompt")
}

// frames is the draft frames sent so far.
func (r *recorder) frames() []draftFrame {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.drafts)
}

func TestDraft(t *testing.T) {
	t.Run("the answer streams whole first, then what was added, and is still posted once", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		var streamed atomic.Int32
		rec, a, l, p := draftTurn(t, withStreamed(&streamed))
		a.chunk("sess-1", "agent_message_chunk", "Hello")
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		a.chunk("sess-1", "agent_message_chunk", " world")
		rec.wait(t, func() bool { return len(rec.drafts) == 2 })
		f := rec.frames()
		if f[0].taskID != 42 || !f[0].d.Full || f[0].d.Offset != 0 || f[0].d.Text != "Hello" || f[0].d.Turn == 0 {
			t.Fatalf("first frame was %+v, want the whole draft of task 42", f[0])
		}
		if f[1].d.Full || f[1].d.Offset != 5 || f[1].d.Text != " world" || f[1].d.Turn != f[0].d.Turn {
			t.Fatalf("second frame was %+v, want what was added from byte 5, same turn", f[1])
		}
		a.sync(l)
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|Hello world"}) || len(rec.drafts) != 2 {
				t.Fatalf("replies %q and %d frames, want the one reply and no frame after it", rec.replies, len(rec.drafts))
			}
		})
		if streamed.Load() != 1 {
			t.Fatalf("counted %d streamed turns, want 1", streamed.Load())
		}
	})

	t.Run("a burst of chunks is one frame per interval, and the turn's end cancels the next", func(t *testing.T) {
		shrink(t, &draftEvery, time.Hour)
		rec, a, l, p := draftTurn(t, agentOpts{})
		var want strings.Builder
		for i := range 100 {
			text := string(rune('a' + i%26))
			want.WriteString(text)
			a.chunk("sess-1", "agent_message_chunk", text)
		}
		a.sync(l)
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		f := rec.frames()
		if len(f) != 1 || !f[0].d.Full || !strings.HasPrefix(want.String(), f[0].d.Text) {
			t.Fatalf("frames were %+v, want one whole frame for the burst", f)
		}
		rec.read(func() {
			if !slices.Equal(rec.replies, []string{"42|" + want.String()}) {
				t.Fatalf("replies were %q, want every chunk in the one reply", rec.replies)
			}
		})
	})

	t.Run("every twentieth frame is whole again, so a dropped one heals", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec, a, _ := midTurn(t, agentOpts{})
		for i := range draftFullEvery + 1 {
			a.chunk("sess-1", "agent_message_chunk", "x")
			rec.wait(t, func() bool { return len(rec.drafts) == i+1 })
		}
		f := rec.frames()
		if last := f[draftFullEvery].d; !last.Full || last.Offset != 0 || last.Text != strings.Repeat("x", draftFullEvery+1) {
			t.Fatalf("frame %d was %+v, want the whole draft", draftFullEvery, last)
		}
		if mid := f[draftFullEvery-1].d; mid.Full || mid.Offset != draftFullEvery-1 || mid.Text != "x" {
			t.Fatalf("frame %d was %+v, want one byte added", draftFullEvery-1, mid)
		}
	})

	t.Run("the reasoning's first sentence goes with the frames", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec, a, l := midTurn(t, agentOpts{})
		a.chunk("sess-1", "agent_thought_chunk", "Reading the")
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		a.chunk("sess-1", "agent_thought_chunk", " file. Then")
		rec.wait(t, func() bool { return len(rec.drafts) == 2 })
		a.chunk("sess-1", "agent_thought_chunk", " the tests.")
		a.sync(l) // the line did not change: no frame
		a.chunk("sess-1", "agent_message_chunk", "Done")
		rec.wait(t, func() bool { return len(rec.drafts) == 3 })
		f := rec.frames()
		if f[0].d.Thought != "Reading the" || f[0].d.Text != "" || f[1].d.Thought != "Reading the file." {
			t.Fatalf("frames were %+v, want the reasoning line as it grew", f)
		}
		if f[2].d.Thought != "Reading the file." || f[2].d.Text != "Done" {
			t.Fatalf("last frame was %+v, want the answer with the last reasoning line", f[2])
		}
	})

	t.Run("an idle session's chunks make no frame", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.chunk("sess-1", "agent_message_chunk", "nobody asked")
		a.sync(l)
		time.Sleep(20 * time.Millisecond) // the frame's timer runs, and finds no task
		if f := rec.frames(); len(f) != 0 {
			t.Fatalf("frames were %+v, want none for an idle session", f)
		}
	})

	t.Run("a load's replay makes no frame", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec := &recorder{kept: keptFor(42, agentlink.Session{Agent: "example-agent", SessionID: "old-1"})}
		a := startAgent(t, rec)
		l := a.readyWith(rec, loadOnlyInit, `{"sessionId":"idle-1"}`)
		l.DeliverTask(context.Background(), 42, "go")
		load := a.expect("session/load")
		a.chunk("old-1", "agent_thought_chunk", "Old thought.")
		a.chunk("old-1", "agent_message_chunk", "Old answer")
		a.answer(load, `{}`)
		p := a.expect("session/prompt")
		a.chunk("old-1", "agent_message_chunk", "New answer")
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		if f := rec.frames(); len(f) != 1 || f[0].d.Text != "New answer" || f[0].d.Thought != "" {
			t.Fatalf("frames were %+v, want only this turn's answer", f)
		}
	})

	t.Run("a frame that waited past its turn's end is dropped", func(t *testing.T) {
		s := &session{}
		s.draft.gen = 1
		(&engineV1{}).sendDraft(s, 0) // would panic on the nil workspace if it went on
		s.draft.gen = 0
		(&engineV1{}).sendDraft(s, 0) // nor for a session with no task
	})

	t.Run("chunks past the turn's end make no frame, until the next turn", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec, a, l, p := draftTurn(t, agentOpts{})
		a.chunk("sess-1", "agent_message_chunk", "Done")
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		a.answer(p, `{"stopReason":"end_turn"}`)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		a.chunk("sess-1", "agent_thought_chunk", "Late thought.")
		a.chunk("sess-1", "agent_message_chunk", " and late")
		a.sync(l)
		time.Sleep(20 * time.Millisecond) // a frame's timer would have run
		if f := rec.frames(); len(f) != 1 {
			t.Fatalf("frames were %+v, want none after the turn's end", f)
		}
	})

	t.Run("a reply taken between two frames makes the next one whole", func(t *testing.T) {
		shrink(t, &draftEvery, 0)
		rec, a, l := midTurn(t, agentOpts{})
		a.chunk("sess-1", "agent_message_chunk", "Hello world")
		rec.wait(t, func() bool { return len(rec.drafts) == 1 })
		e := l.(*link).e
		e.mu.Lock()
		s := e.sessions.byTask[42]
		e.mu.Unlock()
		s.proj.takeReply() // 11 bytes sent, none left
		a.chunk("sess-1", "agent_message_chunk", "ok")
		rec.wait(t, func() bool { return len(rec.drafts) == 2 })
		if f := rec.frames()[1].d; !f.Full || f.Offset != 0 || f.Text != "ok" {
			t.Fatalf("frame was %+v, want the whole of what is left", f)
		}
	})
}

func TestThoughtLine(t *testing.T) {
	long := strings.Repeat("é", maxThoughtLineBytes)
	for _, tc := range []struct{ in, want string }{
		{"  Reading\n the file.  Then the tests.", "Reading the file."},
		{"Is it v1.2 or main.go? Checking.", "Is it v1.2 or main.go?"},
		{"Still thinking", "Still thinking"},
		{"", ""},
		{long, strings.Repeat("é", maxThoughtLineBytes/2) + "…"},
		{"a" + long, "a" + strings.Repeat("é", (maxThoughtLineBytes-2)/2) + "…"},
	} {
		if got := thoughtLine(tc.in); got != tc.want {
			t.Errorf("thoughtLine(%.30q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestThoughtSoFar(t *testing.T) {
	p := newProjector(64, 64, 4)
	p.appendThought("éa")
	if got := p.thoughtSoFar(1); got != "" {
		t.Errorf("thoughtSoFar(1) = %q, want nothing rather than half a rune", got)
	}
	if got := p.thoughtSoFar(2); got != "é" {
		t.Errorf("thoughtSoFar(2) = %q, want é", got)
	}
	if got := p.thoughtSoFar(10); got != "éa" {
		t.Errorf("thoughtSoFar(10) = %q, want all of it", got)
	}
}
