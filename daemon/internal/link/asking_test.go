// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"encoding/json"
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
	waitFor(t, func() bool { return len(asked(t, b)) == 1 }, "a waiting question was never told")
	if _, err := h.tty.outW.Write([]byte("\x1b[2J")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(asked(t, b)) == 2 }, "an answered question was never told")
	if got := asked(t, b); !got[0] || got[1] {
		t.Errorf("told %v, want asking, then not", got)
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
	waitFor(t, func() bool { return len(asked(t, b)) == 1 }, "a waiting question was never told")
	_ = h.tty.Close()
	<-sess.Ended()
	waitFor(t, func() bool { return len(asked(t, b)) == 2 }, "a session that ended was never told to have stopped")
	if got := asked(t, b); got[1] {
		t.Errorf("told %v, want it to have stopped asking", got)
	}
}
