// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"testing"
	"time"
)

// pingsOf starts n pings of the session, each with its own time.
func pingsOf(ss *ServerSession, n int, d time.Duration) chan error {
	errs := make(chan error, n)
	for range n {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), d)
			defer cancel()
			errs <- ss.Ping(ctx, nil)
		}()
	}
	return errs
}

// However many ask at once, one ping is on its way, and one more covers all
// who asked after it was sent.
func TestPingsShareOneOnItsWay(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	st := r.opened(t)
	ss := shSession(t, r.srv, r.id)
	if ss.Answered() {
		t.Fatal("answered before any ping")
	}
	first := pingsOf(ss, 1, 5*time.Second)
	ping := st.next(t)
	rest := pingsOf(ss, 20, 5*time.Second)
	time.Sleep(100 * time.Millisecond) // all of them are waiting
	r.notify(t, "between")             // the second ping has not gone out yet
	carries(t, st, "between")
	shAnswerPing(r.url, r.id, ping, `"result":{}`)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	shAnswerPing(r.url, r.id, st.next(t), `"result":{}`)
	for range 20 {
		if err := <-rest; err != nil {
			t.Fatal(err)
		}
	}
	r.notify(t, "after")
	if line := st.next(t); line == "" || !ss.Answered() {
		t.Fatalf("after two pings: %q, answered %v", line, ss.Answered())
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.pinging != nil || ss.nextPing != nil {
		t.Fatal("a finished ping is still on its way")
	}
}

// One nobody answers ends with its time, and so do those waiting behind it.
func TestPingsBehindOneUnanswered(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	st := r.opened(t)
	ss := shSession(t, r.srv, r.id)
	first := pingsOf(ss, 1, 400*time.Millisecond)
	st.next(t)
	leader := pingsOf(ss, 1, 100*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	joined := pingsOf(ss, 1, 5*time.Second)
	impatient := pingsOf(ss, 1, 20*time.Millisecond)
	for name, errs := range map[string]chan error{"first": first, "leader": leader, "joined": joined, "impatient": impatient} {
		if err := <-errs; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", name, err)
		}
	}
	again := pingsOf(ss, 1, 5*time.Second)
	shAnswerPing(r.url, r.id, st.next(t), `"result":{}`)
	if err := <-again; err != nil {
		t.Fatalf("a ping after them: %v", err)
	}
}
