// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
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

// A send may be the first to learn of a revocation whose notice was lost:
// nothing more is taken from that machine either.
func TestASendToARevokedMachineEndsItsSocket(t *testing.T) {
	for _, why := range []error{ErrMachineDisabled, dataerr.ErrNotFound} {
		raw, auth := &fakeConn{}, &fakeAuth{}
		s, err := NewSession(t.Context(), NewRegistry("a"), auth, Identity{MachineID: 7, UserID: 5}, raw)
		if err != nil {
			t.Fatal(err)
		}
		auth.heldErr, s.checked = why, time.Time{}
		if err := s.Send(wire.Frame{Type: wire.TypeInput, SessionID: 1}); !errors.Is(err, ErrNotConnected) || !raw.closed || raw.count() != 0 {
			t.Errorf("%v: %v, closed %v, sent %d", why, err, raw.closed, raw.count())
		}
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

// joiningConn has somebody else join while the first send is out, which then
// fails.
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

// Somebody who joins while the first one's attach fails asks for the terminal
// themselves: it would stay blank.
func TestAViewerWhoJoinedAFailedAttachAsksAgain(t *testing.T) {
	reg, raw := NewRegistry("a"), &joiningConn{}
	reg.Add(7, raw)
	relay := NewRelay(reg)
	joined := make(chan error, 1)
	raw.join = func() {
		go func() { joined <- relay.Attach(1, 7, &fakeViewer{}) }()
		waitFor(t, func() bool {
			relay.turns.mu.Lock()
			defer relay.turns.mu.Unlock()
			return relay.turns.locks[1].wanted == 2
		}, "nobody joined")
	}
	if err := relay.Attach(1, 7, &fakeViewer{}); err == nil {
		t.Fatal("attached")
	}
	if err := <-joined; err != nil || raw.count() != 1 || relay.Viewers(1) != 1 {
		t.Errorf("%v, asked %d times, %d watching", err, raw.count(), relay.Viewers(1))
	}
}

// blockedConn holds a resize of one session up until it is let go.
type blockedConn struct {
	fakeConn
	session uint64
	letGo   chan struct{}
}

func (c *blockedConn) Send(f wire.Frame) error {
	if f.Type == wire.TypeResize && f.SessionID == c.session {
		<-c.letGo
	}
	return c.fakeConn.Send(f)
}

// One terminal that waits for its machine to be checked holds up no other.
func TestASlowTerminalHoldsUpNoOther(t *testing.T) {
	reg, raw := NewRegistry("a"), &blockedConn{session: 7, letGo: make(chan struct{})}
	reg.Add(11, raw)
	relay, slow, other := NewRelay(reg), &fakeViewer{}, &fakeViewer{}
	for id, v := range map[uint64]*fakeViewer{7: slow, 8: other} {
		if err := relay.Attach(id, 11, v); err != nil {
			t.Fatal(err)
		}
	}
	first := make(chan error, 1)
	go func() { first <- relay.FromViewer(7, slow, resizeFrom(t, 80, 24)) }()
	waitFor(t, func() bool {
		relay.turns.mu.Lock()
		defer relay.turns.mu.Unlock()
		return relay.turns.locks[7] != nil
	}, "the slow one never started")

	done := make(chan struct{})
	go func() {
		defer close(done)
		f := resizeFrom(t, 80, 24)
		f.SessionID = 8
		_ = relay.FromViewer(8, other, f)
		relay.Detach(8, other)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the other one waits too")
	}
	close(raw.letGo)
	if err := <-first; err != nil {
		t.Error(err)
	}
	<-done
	if len(relay.turns.locks) != 0 {
		t.Errorf("kept %d locks", len(relay.turns.locks))
	}
}

// A size that could not be sent goes once it can, as it is by then, with no
// window changing; and not to a terminal nobody watches any more.
func TestASizeNotSentIsSentAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg, raw, auth := NewRegistry("a"), &fakeConn{}, &fakeAuth{}
		if _, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 11, UserID: 5}, raw); err != nil {
			t.Fatal(err)
		}
		relay, stays, leaves := NewRelay(reg), &fakeViewer{}, &fakeViewer{}
		for id, v := range map[uint64]*fakeViewer{7: stays, 8: leaves} {
			if err := relay.Attach(id, 11, v); err != nil {
				t.Fatal(err)
			}
		}
		down := func(err error) {
			auth.mu.Lock()
			auth.heldErr = err
			auth.mu.Unlock()
		}
		time.Sleep(checkedFor)
		down(errors.New("down"))
		for _, f := range []wire.Frame{resizeFrom(t, 100, 40), resizeFrom(t, 90, 30)} {
			if err := relay.FromViewer(7, stays, f); err != nil {
				t.Fatal(err)
			}
		}
		other := resizeFrom(t, 60, 20)
		other.SessionID = 8
		if err := relay.FromViewer(8, leaves, other); err != nil {
			t.Fatal(err)
		}
		relay.Detach(8, leaves)
		time.Sleep(3 * checkedFor)
		if _, n := lastSize(t, raw); n != 0 {
			t.Fatalf("sent %d unchecked", n)
		}
		down(nil)
		time.Sleep(3 * checkedFor)
		if got, n := lastSize(t, raw); got != (wire.Resize{Cols: 90, Rows: 30}) || n != 1 {
			t.Errorf("size %+v, sent %d times", got, n)
		}
		synctest.Wait()
		if len(relay.unsized) != 0 {
			t.Errorf("still trying %v", relay.unsized)
		}
	})
}

// refusingConn counts the sizes it is asked to write and fails them on demand.
type refusingConn struct {
	fakeConn
	refused atomic.Bool
	asked   atomic.Int32
}

func (c *refusingConn) Send(f wire.Frame) error {
	if f.Type == wire.TypeResize {
		c.asked.Add(1)
		if c.refused.Load() {
			return errors.New("down")
		}
	}
	return c.fakeConn.Send(f)
}

// A size that goes through between two that could not leaves one retry
// waiting, not one for each failure.
func TestASizeIsRetriedOnceAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg, raw := NewRegistry("a"), &refusingConn{}
		reg.Add(11, raw)
		relay, v := NewRelay(reg), &fakeViewer{}
		if err := relay.Attach(7, 11, v); err != nil {
			t.Fatal(err)
		}
		for i, refused := range []bool{true, false, true} {
			raw.refused.Store(refused)
			if err := relay.FromViewer(7, v, resizeFrom(t, uint16(100-10*i), 30)); (err != nil) != refused {
				t.Fatalf("size %d: %v", i, err)
			}
			time.Sleep(checkedFor / 10)
		}
		before := raw.asked.Load()
		time.Sleep(10*checkedFor + checkedFor/2)
		if n := raw.asked.Load() - before; n != 10 {
			t.Errorf("tried %d times in ten seconds", n)
		}
		raw.refused.Store(false)
		time.Sleep(3 * checkedFor)
		synctest.Wait()
		if got, n := lastSize(t, &raw.fakeConn); got != (wire.Resize{Cols: 80, Rows: 30}) || n != 2 {
			t.Errorf("size %+v, written %d times", got, n)
		}
		if len(relay.unsized) != 0 {
			t.Errorf("still trying %v", relay.unsized)
		}
	})
}

// Whoever wants to know is told once of each connection that becomes held,
// from the start or later, and not of one whose token was replaced or that
// another took the machine from.
func TestAConnectionThatBecomesHeldIsSaid(t *testing.T) {
	reg, auth := NewRegistry("a"), &fakeAuth{held: true}
	var said []Identity
	reg.OnHeld = func(id Identity) { said = append(said, id) }
	connect := func() *Session {
		t.Helper()
		s, err := NewSession(t.Context(), reg, auth, Identity{MachineID: 7, UserID: 5}, &fakeConn{})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	connect()
	if len(said) != 1 || said[0].MachineID != 7 || said[0].UserID != 5 {
		t.Fatalf("held from the start: %+v", said)
	}
	auth.held = false
	s := connect()
	auth.held = true
	for range 2 {
		if err := s.Heartbeat(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(said) != 2 {
		t.Errorf("held since: said %d times", len(said))
	}
	auth.held = false
	displaced, last := connect(), connect()
	displaced.SetHeld(true, displaced.Holds())
	auth.heldErr = ErrUnknownToken
	last.checked = time.Time{}
	if err := last.Send(wire.Frame{Type: wire.TypeInput, SessionID: 1}); !errors.Is(err, ErrNotConnected) || !last.Held() {
		t.Errorf("a token replaced: %v", err)
	}
	if len(said) != 2 {
		t.Errorf("said of one that ends: %+v", said[2:])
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
