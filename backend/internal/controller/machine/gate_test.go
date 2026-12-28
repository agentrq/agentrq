// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// A server not told of a removal refuses once its last answer is old, to a
// connection taken from the registry before it too.
func TestNothingNewIsSentToAHeldMachine(t *testing.T) {
	ctx := context.Background()
	auth := &fakeAuth{}
	reg := NewRegistry("b")
	raw := &fakeConn{}
	s, err := NewSession(ctx, reg, auth, Identity{MachineID: 7, UserID: 5}, raw)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := reg.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	frame := wire.Frame{Type: wire.TypeInput, SessionID: 1}
	old := func() {
		s.checking.Lock()
		s.checked = s.checked.Add(-checkedFor)
		s.checking.Unlock()
	}
	heldIs := func(held bool, err error) {
		auth.mu.Lock()
		auth.held, auth.heldErr = held, err
		auth.mu.Unlock()
	}

	heldIs(true, nil)
	if err := conn.Send(frame); err != nil || raw.count() != 1 {
		t.Fatalf("within the time an answer is good for: %v, %d", err, raw.count())
	}
	old()
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) || raw.count() != 1 {
		t.Fatalf("after it: %v, %d", err, raw.count())
	}
	if _, err := reg.Get(7); !errors.Is(err, ErrNotConnected) {
		t.Error("the other senders were not told")
	}
	// What ends something still goes, also over a connection taken earlier.
	if err := reg.sendEnding(7, killFrame(1)); err != nil || raw.count() != 2 {
		t.Errorf("an end: %v, %d", err, raw.count())
	}
	if !StopSession(7, 1, conn.Send) || raw.count() != 3 {
		t.Errorf("a stop: %d", raw.count())
	}

	heldIs(false, nil)
	if err := conn.Send(frame); err != nil || raw.count() != 4 {
		t.Errorf("let in again: %v, %d", err, raw.count())
	}
	// Told here: no waiting for the answer to grow old.
	heldIs(true, nil)
	reg.HoldAccount(5)
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) {
		t.Errorf("held here: %v", err)
	}

	heldIs(true, ErrUnknownToken)
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) {
		t.Errorf("a token renewed since: %v", err)
	}
	// Not knowing is not sending, and is said.
	down := errors.New("down")
	heldIs(false, down)
	if err := conn.Send(frame); !errors.Is(err, down) || raw.count() != 4 {
		t.Errorf("while not knowing: %v, %d", err, raw.count())
	}
}

// A new token was stored as sent by the check just made, so no second one can
// leave it stored and unsent; a failed check is not made again for each key.
func TestANewTokenGoesAndAFailureIsAskedOnce(t *testing.T) {
	reg := NewRegistry("a")
	raw, auth := &fakeConn{}, &fakeAuth{}
	s, err := NewSession(context.Background(), reg, auth, Identity{MachineID: 7, UserID: 5}, raw)
	if err != nil {
		t.Fatal(err)
	}
	auth.heldErr = errors.New("down")
	s.checked = time.Time{}
	if err := s.Send(RenewTokenFrame("fresh")); err != nil || raw.count() != 1 || auth.asked != 0 {
		t.Errorf("the token: %v, sent %d, asked %d", err, raw.count(), auth.asked)
	}
	for range 3 {
		if err := s.Send(wire.Frame{Type: wire.TypeInput, SessionID: 1}); !errors.Is(err, errNotChecked) {
			t.Fatal(err)
		}
	}
	if auth.asked != 1 || raw.count() != 1 {
		t.Errorf("asked %d times, sent %d", auth.asked, raw.count())
	}
}

type pinged struct {
	fakeConn
	n int
}

func (p *pinged) Ping() { p.n++ }

func TestAGatedConnectionIsPinged(t *testing.T) {
	reg := NewRegistry("a")
	raw := &pinged{}
	if _, err := NewSession(context.Background(), reg, &fakeAuth{}, Identity{MachineID: 7}, raw); err != nil {
		t.Fatal(err)
	}
	reg.Recheck(7)
	if raw.n != 1 {
		t.Errorf("pinged %d times", raw.n)
	}
}

// An attach that could not be sent leaves no viewer behind: the next one asks
// again.
func TestAnAttachNotSentLeavesNoViewer(t *testing.T) {
	reg := NewRegistry("a")
	raw := &fakeConn{sendErr: errors.New("gone")}
	if _, err := NewSession(context.Background(), reg, &fakeAuth{}, Identity{MachineID: 7}, raw); err != nil {
		t.Fatal(err)
	}
	relay := NewRelay(reg)
	if err := relay.Attach(1, 7, &fakeViewer{}); err == nil {
		t.Fatal("attached")
	}
	raw.sendErr = nil
	if err := relay.Attach(1, 7, &fakeViewer{}); err != nil || raw.count() != 1 {
		t.Errorf("the next one: %v, sent %d", err, raw.count())
	}
}

// A daemon that waits to hear its machine is accepted is told once, on an
// answer that says it will be.
func TestAWaitingDaemonIsToldOnce(t *testing.T) {
	reg := NewRegistry("a")
	raw := &fakeConn{}
	s, err := NewSession(context.Background(), reg, &fakeAuth{}, Identity{MachineID: 7, UserID: 5}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Accept(); err != nil || raw.count() != 0 {
		t.Errorf("one that does not wait: %v, sent %d", err, raw.count())
	}
	s.SetCapabilities([]string{wire.CapabilityAwaitsAccept})
	raw.sendErr = errors.New("gone")
	if err := s.Accept(); err == nil {
		t.Error("a send that failed was taken as told")
	}
	raw.sendErr = nil
	for range 2 {
		if err := s.Accept(); err != nil {
			t.Fatal(err)
		}
	}
	if raw.count() != 1 {
		t.Errorf("told %d times", raw.count())
	}
}

func TestTheAnswerToADaemonSaysItWillBeTold(t *testing.T) {
	srv := newServer(t, testHandler(&liveAuth{token: "good", identity: Identity{MachineID: 7}}, NewRegistry("a"), nil))
	_, resp, err := dial(t, srv, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get(wire.AcceptsHeader) == "" {
		t.Errorf("headers %v", resp.Header)
	}
}

// joiningConn has somebody else join while the first send is out, then fails.
type joiningConn struct {
	fakeConn
	join func()
}

func (c *joiningConn) Send(f wire.Frame) error {
	if join := c.join; join != nil {
		c.join = nil
		join()
		return errors.New("gone")
	}
	return c.fakeConn.Send(f)
}

func TestAViewerWhoJoinedAFailedAttachIsClosed(t *testing.T) {
	reg := NewRegistry("a")
	raw := &joiningConn{}
	if _, err := NewSession(context.Background(), reg, &fakeAuth{}, Identity{MachineID: 7}, raw); err != nil {
		t.Fatal(err)
	}
	relay := NewRelay(reg)
	second := &fakeViewer{}
	raw.join = func() {
		if err := relay.Attach(1, 7, second); err != nil {
			t.Error(err)
		}
	}
	if err := relay.Attach(1, 7, &fakeViewer{}); err == nil {
		t.Fatal("attached")
	}
	if !second.closed {
		t.Error("left watching a terminal nobody asked for")
	}
}

// What the server types itself, a /clear or another model, is not taken as
// typed while the machine cannot be checked. A viewer's key is dropped, and
// the terminal stays open.
func TestWhatTheServerTypesIsNotLostUnsaid(t *testing.T) {
	reg := NewRegistry("a")
	raw, auth := &fakeConn{}, &fakeAuth{}
	s, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7, UserID: 5}, raw)
	if err != nil {
		t.Fatal(err)
	}
	relay, v := NewRelay(reg), &fakeViewer{}
	if err := relay.Attach(1, 7, v); err != nil {
		t.Fatal(err)
	}
	down := errors.New("down")
	auth.heldErr = down
	s.checked = time.Time{}
	before := raw.count()

	if err := relay.SendInput(7, 1, []byte("/clear\r")); !errors.Is(err, down) {
		t.Errorf("the server's own: %v", err)
	}
	for _, f := range []wire.Frame{
		{Type: wire.TypeInput, SessionID: 1, Payload: []byte("l")},
		{Type: wire.TypeResize, SessionID: 1, Payload: []byte(`{"cols":80,"rows":24}`)},
	} {
		if err := relay.FromViewer(1, v, f); err != nil {
			t.Errorf("a viewer's: %v", err)
		}
	}
	if raw.count() != before {
		t.Errorf("sent %d unchecked", raw.count()-before)
	}

	// A connection that is gone is no failed check: the terminal ends.
	auth.heldErr = nil
	s.checked = time.Time{}
	raw.sendErr = errors.New("gone")
	if err := relay.FromViewer(1, v, wire.Frame{Type: wire.TypeInput, SessionID: 1}); err == nil {
		t.Error("typing into a connection that is gone")
	}
}

// slowAuth answers one question late: what it read, it read before during ran.
type slowAuth struct {
	*fakeAuth
	during func()
}

func (a *slowAuth) Held(ctx context.Context, id Identity) (bool, error) {
	held, err := a.fakeAuth.Held(ctx, id)
	if during := a.during; during != nil {
		a.during = nil
		during()
	}
	return held, err
}

// An answer read before a newer one held the machine lets nothing in, whoever
// asked for it.
func TestAnOlderAnswerDoesNotLetAHeldMachineIn(t *testing.T) {
	key := wire.Frame{Type: wire.TypeInput, SessionID: 1}
	for name, tc := range map[string]struct {
		asks func(*Session) error
		// hold is how the newer answer comes.
		hold func(*Session)
	}{
		"a pong, held by a send": {
			func(s *Session) error { return s.Heartbeat(context.Background()) },
			func(s *Session) { _ = s.Send(key) },
		},
		"a send, held by a pong": {
			func(s *Session) error { return s.Send(key) },
			func(s *Session) { _ = s.Heartbeat(context.Background()) },
		},
		"a send, held by the account": {
			func(s *Session) error { return s.Send(key) },
			func(s *Session) { s.registry.HoldAccount(5) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			reg, raw, auth := NewRegistry("a"), &fakeConn{}, &slowAuth{fakeAuth: &fakeAuth{}}
			s, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7, UserID: 5}, raw)
			if err != nil {
				t.Fatal(err)
			}
			s.checked = time.Time{}
			auth.during = func() {
				auth.fakeAuth.mu.Lock()
				auth.held = true
				auth.fakeAuth.mu.Unlock()
				tc.hold(s)
			}
			_ = tc.asks(s)
			if _, err := reg.Get(7); !errors.Is(err, ErrNotConnected) {
				t.Errorf("let in: %v", err)
			}
			if raw.count() != 0 {
				t.Errorf("sent %d", raw.count())
			}

			// An answer from after it does.
			auth.fakeAuth.mu.Lock()
			auth.held = false
			auth.fakeAuth.mu.Unlock()
			if err := s.Heartbeat(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := reg.Get(7); err != nil || s.Held() {
				t.Errorf("confirmed, and still held: %v", err)
			}
		})
	}
}
