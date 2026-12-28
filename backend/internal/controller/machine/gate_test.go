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
	// Not knowing is not sending: typing is dropped, anything else refused.
	down := errors.New("down")
	heldIs(false, down)
	if err := conn.Send(frame); err != nil || raw.count() != 4 {
		t.Errorf("typing while not knowing: %v, %d", err, raw.count())
	}
	other, err := wire.ControlFrame(wire.Control{Op: wire.OpStartSession})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Send(other); !errors.Is(err, down) || raw.count() != 4 {
		t.Errorf("a start while not knowing: %v, %d", err, raw.count())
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
		if err := s.Send(wire.Frame{Type: wire.TypeInput, SessionID: 1}); err != nil {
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
