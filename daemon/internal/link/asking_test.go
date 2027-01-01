// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// quickQuestions shortens the watch for one test, set before the link runs.
func quickQuestions(t *testing.T) {
	t.Helper()
	after, poll := askingAfter, askingPoll
	askingAfter, askingPoll = 60*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { askingAfter, askingPoll = after, poll })
}

// asked is what the daemon has said of whether session 9 is asking, in order.
func asked(t *testing.T, b *fakeBackend) []bool {
	t.Helper()
	var out []bool
	for _, c := range b.controls(t, wire.OpSessionAsking) {
		var a wire.SessionAsking
		if err := json.Unmarshal(c.Body, &a); err != nil {
			t.Fatal(err)
		}
		if a.SessionID == 9 {
			out = append(out, a.Asking)
		}
	}
	return out
}

// A question that waits on screen points the person at the terminal, and once
// it is answered the pointer goes.
func TestAQuestionThatWaitsIsToldAndItsAnswerToo(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(switchQuestion(false)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(asked(t, b)) == 2 }, "a waiting question was never told")
	if _, err := h.tty.outW.Write([]byte("\x1b[2J")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(asked(t, b)) == 3 }, "an answered question was never told")
	if got := asked(t, b); got[0] || !got[1] || got[2] {
		t.Errorf("told %v, want not asking on connecting, then asking, then not", got)
	}
}

// A session that ends while asking is not left pointed at.
func TestASessionThatEndsAskingIsToldToHaveStopped(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	sess := restoreClaudeCode(t, h, "agentrq-workspace")
	if _, err := h.tty.outW.Write(switchQuestion(false)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(asked(t, b)) == 2 }, "a waiting question was never told")
	_ = h.tty.Close()
	<-sess.Ended()
	waitFor(t, func() bool { return len(asked(t, b)) == 3 }, "a session that ended was never told to have stopped")
	if got := asked(t, b); got[2] {
		t.Errorf("told %v, want it to have stopped asking", got)
	}
}

// The issue: the backend may still hold "asking" from before a reconnect, for
// a question gone since. Each connection tells it once, asking or not.
func TestEachConnectionTellsWhetherASessionIsAsking(t *testing.T) {
	quickQuestions(t)
	b := newBackend(t)
	h := start(t, b)
	restoreClaudeCode(t, h, "agentrq-workspace")
	waitFor(t, func() bool { return len(asked(t, b)) == 1 }, "a session not asking was never told on connecting")
	time.Sleep(3 * askingAfter)
	if got := asked(t, b); len(got) != 1 || got[0] {
		t.Errorf("told %v, want not asking, once", got)
	}
}

// discard is a stream's sender that drops what it is sent.
type discard struct{}

func (discard) Send(wire.Frame) error { return nil }

// A question the backend cannot be told of is logged, and the watch goes on.
func TestAQuestionThatCannotBeToldIsLogged(t *testing.T) {
	quickQuestions(t)
	var logged syncBuffer
	l := &Link{streams: newStreams(), Log: slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	p := l.streams.open(9, 120, 30, discard{})
	if _, err := p.Screen.Write(switchQuestion(false)); err != nil {
		t.Fatal(err)
	}
	closed := &Conn{out: make(chan []byte, 1), done: make(chan struct{})}
	close(closed.done)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		l.watchQuestions(ctx, closed)
		close(stopped)
	}()
	waitFor(t, func() bool { return strings.Contains(logged.String(), "could not say whether a session is asking") }, "a question that could not be told was not logged")
	cancel()
	<-stopped
}

// Esc is typed for the person who asks, into this profile's session, and never
// over an open question, where it is an answer.
func TestAnInterruptTypesEsc(t *testing.T) {
	b := newBackend(t)
	var logged syncBuffer
	h := start(t, b, func(l *Link) { l.Log = slog.New(slog.NewTextHandler(&logged, nil)) })
	restoreClaudeCode(t, h, "agentrq-workspace")
	interrupt := func(id uint64) {
		b.send(t, controlFrame(t, wire.OpInterruptSession, wire.InterruptSession{SessionID: id}))
	}
	// Answered once the earlier ones are done with.
	settle := func() {
		n := len(b.controls(t, wire.OpSessionState))
		b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 404}))
		waitFor(t, func() bool { return len(b.controls(t, wire.OpSessionState)) > n }, "no answer")
	}
	escapes := func() int { return bytes.Count(h.tty.written(), []byte{0x1b}) }

	interrupt(404)
	unreadable, err := wire.ControlFrame(wire.Control{Op: wire.OpInterruptSession, Body: []byte(`"seven"`)})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, unreadable)
	// An agent back at its prompt is typed nothing.
	pump, _ := h.link.streams.get(9)
	interrupt(9)
	waitFor(t, func() bool { return strings.Contains(logged.String(), "no turn running") }, "an idle prompt was not left alone")
	if n := escapes(); n != 0 {
		t.Fatalf("%d escapes into an idle prompt", n)
	}
	turn := "\x1b[2J\x1b[H✻ Herding… (14s · ↓ 4 tokens)\r\n  esc to interrupt"
	if _, err := h.tty.outW.Write([]byte(turn)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, pump.Screen.Interruptible, "the turn never showed")
	interrupt(9)
	waitFor(t, func() bool { return escapes() == 1 }, "Esc was never typed")
	// A terminal that takes nothing is logged and left.
	h.tty.breakWrites(io.ErrClosedPipe)
	interrupt(9)
	waitFor(t, func() bool { return strings.Contains(logged.String(), "could not interrupt a session") }, "a write that failed was not logged")
	h.tty.breakWrites(nil)

	// One that reads nothing holds up no other frame.
	held := make(chan struct{})
	h.tty.holdWrites(held)
	interrupt(9)
	settle()
	// More asked meanwhile are not kept, to arrive after the turn.
	interrupt(9)
	interrupt(9)
	waitFor(t, func() bool { return strings.Count(logged.String(), "already waits to be read") == 2 }, "the interrupts were kept")
	close(held)
	h.tty.holdWrites(nil)
	waitFor(t, func() bool { return escapes() == 2 }, "Esc was never typed")
	settle()
	if n := escapes(); n != 2 {
		t.Errorf("%d escapes, want 2", n)
	}

	if _, err := h.tty.outW.Write(switchQuestion(false)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return pump.Screen.Asking() }, "the question never showed")
	interrupt(9)
	settle()
	waitFor(t, func() bool { return strings.Contains(logged.String(), "not interrupting") }, "the question was not seen")
	if got := escapes(); got != 2 {
		t.Errorf("Esc typed %d times", got)
	}
}
