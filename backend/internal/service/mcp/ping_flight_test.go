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
			errs <- ss.Reach(context.Background(), d)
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
	if ss.pinging != nil {
		t.Fatal("a finished ping is still on its way")
	}
}

// Who asks behind a slow answer has all of its own time to be answered.
func TestAPingBehindASlowAnswerHasItsOwnTime(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	st := r.opened(t)
	ss := shSession(t, r.srv, r.id)
	const slow, timeout = 300 * time.Millisecond, 500 * time.Millisecond
	first := pingsOf(ss, 1, timeout)
	ping := st.next(t)
	behind := pingsOf(ss, 1, timeout)
	for _, errs := range []chan error{first, behind} {
		time.Sleep(slow)
		shAnswerPing(r.url, r.id, ping, `"result":{}`)
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if errs == first {
			ping = st.next(t)
		}
	}
}

// A client silent for a ping's whole time is silent for who waits behind it
// too, and is asked again by the next.
func TestPingsBehindOneUnanswered(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	st := r.opened(t)
	ss := shSession(t, r.srv, r.id)
	first := pingsOf(ss, 1, 300*time.Millisecond)
	st.next(t)
	behind := pingsOf(ss, 2, 5*time.Second)
	impatient, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err := ss.Reach(impatient, 5*time.Second); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 200*time.Millisecond {
		t.Errorf("impatient: %v after %v", err, time.Since(began))
	}
	for _, errs := range []chan error{first, behind, behind} {
		if err := <-errs; !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("those behind waited %v", took)
	}
	again := pingsOf(ss, 1, 5*time.Second)
	shAnswerPing(r.url, r.id, st.next(t), `"error":{"code":-32601,"message":"no"}`)
	if err := <-again; err != nil {
		t.Fatalf("a ping after them, answered with an error: %v", err)
	}
}

// A ping stuck on a stream is over in its time, and holds up none on the next
// stream, nor sends one there.
func TestAPingStuckOnAStream(t *testing.T) {
	r := newTakeoverRig(t, time.Second)
	r.opened(t)
	ss := shSession(t, r.srv, r.id)
	s := ss.out.(*httpSession)
	s.mu.Lock()
	dead := s.standalone
	s.mu.Unlock()
	dead.mu.Lock() // as a write to a full socket holds it
	defer dead.mu.Unlock()

	began := time.Now()
	stuck := pingsOf(ss, 1, 800*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	behind := pingsOf(ss, 1, 5*time.Second)
	time.Sleep(30 * time.Millisecond)
	s.mu.Lock()
	s.standalone = nil // taken over
	s.mu.Unlock()
	st := r.opened(t)
	fresh := pingsOf(ss, 1, 5*time.Second)
	shAnswerPing(r.url, r.id, st.next(t), `"result":{}`)
	if err := <-fresh; err != nil || time.Since(began) > 700*time.Millisecond {
		t.Fatalf("on the new stream: %v after %v", err, time.Since(began))
	}
	if err := <-stuck; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stuck: %v", err)
	}
	if err := <-behind; !errors.Is(err, errStreamReplaced) {
		t.Errorf("behind it: %v", err)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("the stuck ping took %v", took)
	}
	r.notify(t, "after")
	carries(t, st, "after") // and no other ping before it
}
