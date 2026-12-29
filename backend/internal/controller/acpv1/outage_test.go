// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

const (
	theQuestion = "is it done?"
	endTurn     = `{"stopReason":"end_turn"}`
)

// leftRunning is running, whose task is still unfinished once its turn ends.
func leftRunning() *recorder {
	rec := running()
	rec.unfinished = true
	return rec
}

// gaveOut checks how many questions were given out, and that no turn is left
// marked, once the link has no turn left.
func (r *recorder) gaveOut(t *testing.T, l agentlink.Link, want int) {
	t.Helper()
	waitFor(t, func() bool { return len(l.(*link).Tasks()) == 0 })
	r.read(func() {
		if r.outageAsks != want || len(r.cut) != 0 {
			t.Fatalf("%d questions were given out and %+v is left marked, want %d and nothing", r.outageAsks, r.cut, want)
		}
	})
}

// A turn that was taken over ran while AgentRQ was away. One that leaves its
// task ongoing, with nothing waiting, has its agent asked about it, once.
func TestAskAfterOutage(t *testing.T) {
	t.Run("the agent is asked at once, and only once", func(t *testing.T) {
		rec := leftRunning()
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.chunk("old-1", "agent_message_chunk", "Could not reach AgentRQ.")
		a.ends(endTurn)
		p := a.expectPrompt("old-1", theQuestion)
		rec.read(func() {
			if !slices.Equal(rec.log, []string{"reply:Could not reach AgentRQ.", "usage:"}) {
				t.Errorf("before the question the human read %q, want the answer and its footer", rec.log)
			}
			if len(rec.cut) != 1 || !rec.cut[0].Asked || len(rec.turnStarts) != 1 {
				t.Errorf("marked %+v and showed %d turns starting, want the question's", rec.cut, len(rec.turnStarts))
			}
			if len(rec.blocked) != 0 {
				t.Errorf("moved %v to blocked, want the task left alone", rec.blocked)
			}
		})
		a.answer(p, endTurn) // and the task is ongoing still
		rec.gaveOut(t, l, 1)
		a.quiet()
	})

	t.Run("a question another server takes over is not followed by a second", func(t *testing.T) {
		rec := leftRunning()
		rec.cut[0].Asked = true
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.ends(endTurn)
		rec.wait(t, func() bool { return rec.ends(42) == 1 })
		rec.gaveOut(t, l, 0)
		a.quiet()
	})

	t.Run("one cut off before it was put is carried on, not asked again", func(t *testing.T) {
		rec := leftRunning()
		a, _ := takenOver(t, rec)
		rec.read(func() { rec.onAsk = func() { go a.hub.CloseAll("bye") } })
		a.caughtUp()
		a.ends(endTurn)
		rec.gone(t)
		rec.read(func() {
			if len(rec.cut) != 1 || !rec.cut[0].Asked {
				t.Fatalf("marked %+v, want the question, for the next connection; log %q, blocked %v", rec.cut, rec.log, rec.blocked)
			}
			rec.links = nil
		})
		b := startAgentWith(t, rec, agentOpts{newer: true})
		b.control(`{"agentrqBridge":"turn"}`)
		b.answer(b.expect("initialize"), string(fixture(t, "initialize.response.json")))
		b.answer(b.expect("session/new"), `{"sessionId":"idle-1"}`)
		b.answer(b.expect("session/resume"), `{}`)
		b.answer(b.expectPrompt("old-1", carriesOn), endTurn)
		rec.gaveOut(t, rec.link(t), 1)
		b.quiet()
	})

	for name, c := range map[string]struct {
		before func(*recorder)
		result string
	}{
		"a finished task, or one that waits":        {before: func(r *recorder) { r.unfinished = false }},
		"a turn the person stopped before its end":  {before: func(r *recorder) { r.onEndTurn = func() { r.MarkAgentTurn(context.Background(), 42, time.Time{}) } }},
		"a turn another server took meanwhile":      {before: func(r *recorder) { r.onEndTurn = func() { r.read(func() { r.cut[0].CarryOns++ }) } }},
		"a turn cancelled":                          {result: `{"stopReason":"cancelled"}`},
		"a turn whose end the person has a note of": {result: `{"stopReason":"max_tokens"}`},
	} {
		t.Run("nothing is asked after "+name, func(t *testing.T) {
			rec := leftRunning()
			a, l := takenOver(t, rec)
			if c.before != nil {
				rec.read(func() { c.before(rec) })
			}
			a.caughtUp()
			if c.result == "" {
				c.result = endTurn
			}
			a.ends(c.result)
			waitFor(t, func() bool { return len(l.(*link).Tasks()) == 0 })
			rec.read(func() {
				if rec.outageAsks != 0 {
					t.Fatalf("asked %d times, want never", rec.outageAsks)
				}
			})
			a.quiet()
		})
	}

	t.Run("nothing is asked after a turn that failed", func(t *testing.T) {
		rec := leftRunning()
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.write(`{"jsonrpc":"2.0","id":0,"error":{"code":-32603,"message":"boom"}}`)
		rec.wait(t, func() bool { return len(rec.blocked) == 1 })
		rec.gaveOut(t, l, 0)
	})

	t.Run("nothing is asked after a turn that ran through no outage", func(t *testing.T) {
		rec := &recorder{unfinished: true}
		a := startAgentWith(t, rec, agentOpts{newer: true})
		a.control(`{"agentrqBridge":"turn"}`)
		l := a.ready(rec, `{"sessionId":"idle-1"}`)
		a.turn(rec, l, 42, "idle-1", "end_turn")
		rec.gaveOut(t, l, 0)
		a.quiet()
	})

	t.Run("a message that waits goes to the agent instead", func(t *testing.T) {
		rec := leftRunning()
		rec.written = []agentlink.Message{{Text: "also this", At: turnStart.Add(time.Second)}}
		a, l := takenOver(t, rec)
		a.caughtUp()
		a.ends(endTurn)
		a.answer(a.expectPrompt("old-1", "[Reply to task "+b62(42)+"] also this"), endTurn)
		rec.gaveOut(t, l, 1) // given out, and taken back
		a.quiet()
	})

	t.Run("the hourly status check, on its way already, is the question", func(t *testing.T) {
		rec := leftRunning()
		a, l := takenOver(t, rec)
		l.DeliverTask(agentlink.WithStatusCheck(context.Background()), 42, "how is it going?")
		a.caughtUp()
		a.ends(endTurn)
		a.answer(a.expectPrompt("old-1", "how is it going?"), endTurn)
		rec.gaveOut(t, l, 1)
		a.quiet()
	})

	t.Run("a Stop as the question is marked drops it", func(t *testing.T) {
		rec := leftRunning()
		a, l := takenOver(t, rec)
		rec.read(func() { rec.onAsk = func() { l.CancelTask(context.Background(), 42) } })
		a.caughtUp()
		a.ends(endTurn)
		rec.wait(t, func() bool { return rec.outageAsks == 1 })
		rec.gaveOut(t, l, 1)
		a.quiet()
	})

	// Another task's turn holds the slot, and this one moves on behind it.
	for name, c := range map[string]struct {
		meanwhile func(*recorder, agentlink.Link)
		then      string // what the agent is prompted with next, "" for nothing
	}{
		"nothing changed":               {func(*recorder, agentlink.Link) {}, theQuestion},
		"the task was finished":         {func(r *recorder, _ agentlink.Link) { r.read(func() { r.unfinished = false }) }, ""},
		"the person stopped it":         {func(_ *recorder, l agentlink.Link) { l.CancelTask(context.Background(), 42) }, ""},
		"the person wrote to the agent": {func(_ *recorder, l agentlink.Link) { l.DeliverTask(context.Background(), 42, "do more") }, "do more"},
	} {
		t.Run("behind another turn, "+name, func(t *testing.T) {
			rec := leftRunning()
			a, l := takenOver(t, rec)
			l.DeliverTask(context.Background(), 43, "another task")
			a.caughtUp()
			a.ends(endTurn)
			a.answer(a.expect("session/new"), `{"sessionId":"new-1"}`)
			p := a.expectPrompt("new-1", "another task")
			rec.wait(t, func() bool { return rec.outageAsks == 1 })
			waitFor(t, func() bool { return !l.(*link).Runs(42) })
			c.meanwhile(rec, l)
			footers := rec.turnEnds(42)
			rec.read(func() { rec.cut = slices.DeleteFunc(rec.cut, func(c agentlink.CutTurn) bool { return c.TaskID == 43 }) })
			a.answer(p, endTurn)
			if c.then != "" {
				a.answer(a.expectPrompt("old-1", c.then), endTurn)
				rec.wait(t, func() bool { return rec.ends(42) == footers+1 })
			}
			rec.gaveOut(t, l, 1)
			if c.then == "" && rec.turnEnds(42) != footers {
				t.Error("a question that was not put ended a turn on the page")
			}
			a.quiet()
		})
	}
}

// The turn's end names what the bridge offers, and Asked is no part of it: a
// server that knows nothing of it takes the turn over all the same.
func TestAskedIsNoPartOfTheToken(t *testing.T) {
	plain, asked := agentlink.CutTurn{StartedAt: turnStart}, agentlink.CutTurn{StartedAt: turnStart, Asked: true}
	if plain.Token() != asked.Token() || !strings.Contains(plain.Token(), ".") {
		t.Fatalf("tokens %q and %q, want the same", plain.Token(), asked.Token())
	}
}
