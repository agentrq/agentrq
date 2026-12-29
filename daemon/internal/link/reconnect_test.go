// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"bytes"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agentrq/agentrq/daemon/wire"
)

// waitClock is the reconnect loop's clock: each wait ends at once and is handed
// to the test.
type waitClock chan time.Duration

func (c waitClock) After(d time.Duration) <-chan time.Time {
	c <- d
	ch := make(chan time.Time, 1)
	ch <- time.Time{}
	return ch
}

func (c waitClock) next(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon never waited to reconnect")
		return 0
	}
}

// sendPong sends a pong carrying data. It is read before anything that follows
// it on the socket, a close included.
func (b *fakeBackend) sendPong(t *testing.T, data string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	ws := b.sockets[len(b.sockets)-1]
	if err := ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second)); err != nil {
		t.Fatalf("pong: %v", err)
	}
}

// closeSocket ends the connection with a close frame, as a server does.
func (b *fakeBackend) closeSocket(t *testing.T, code int) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	ws := b.sockets[len(b.sockets)-1]
	if err := ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, "account moved"), time.Now().Add(5*time.Second)); err != nil {
		t.Fatalf("close: %v", err)
	}
}

// refuseNext makes the backend refuse the next n dials.
func (b *fakeBackend) refuseNext(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rejectAt = b.conns + n
}

func TestTheWaitStartsOverOnlyAfterAConnectionThatWorked(t *testing.T) {
	const ms = time.Millisecond
	// With the random part at one half.
	for name, tc := range map[string]struct {
		refused int             // dials refused before the first connection
		after   int             // dials refused after the first drop
		worked  []bool          // whether each connection answered a keepalive
		want    []time.Duration // every wait, in order
	}{
		"each drop of a good connection is short": {
			worked: []bool{true, true, true},
			want:   []time.Duration{3000 * ms, 3000 * ms, 3000 * ms},
		},
		"a server that drops or stays silent is not hammered": {
			worked: []bool{false, false, false, false},
			want:   []time.Duration{750 * ms, 1500 * ms, 3000 * ms, 6000 * ms},
		},
		"an outage after a good connection backs off": {
			after:  3,
			worked: []bool{true},
			want:   []time.Duration{3000 * ms, 1500 * ms, 3000 * ms, 6000 * ms},
		},
		"a good connection forgets the failures before it": {
			refused: 4,
			worked:  []bool{true, false, false},
			want:    []time.Duration{750 * ms, 1500 * ms, 3000 * ms, 6000 * ms, 3000 * ms, 1500 * ms, 3000 * ms},
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			b.rejectAt = tc.refused
			clock := make(waitClock, 64)

			start(t, b, func(l *Link) {
				l.Rand = func() float64 { return 0.5 }
				l.After = clock.After
			})
			var got []time.Duration
			for range tc.refused {
				got = append(got, clock.next(t))
			}
			for i, worked := range tc.worked {
				waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > i }, "it did not come back")
				if worked {
					b.sendPong(t, keepalive)
				}
				if i == 0 {
					b.refuseNext(tc.after)
				}
				b.dropSocket(t)
				got = append(got, clock.next(t))
				if i == 0 {
					for range tc.after {
						got = append(got, clock.next(t))
					}
				}
			}

			if !slices.Equal(got, tc.want) {
				t.Fatalf("waits = %v, want %v", got, tc.want)
			}
		})
	}
}

// A server that moves a machine to another one says so, often right after an
// outage and before the first keepalive: that outage's long wait is over. One
// that only ever sends it on is backed off.
func TestAMachineSentOnComesBackSoon(t *testing.T) {
	const ms = time.Millisecond
	// After five refused dials, with the random part at one half.
	for name, tc := range map[string]struct {
		code int
		want []time.Duration
	}{
		"sent on":     {websocket.CloseGoingAway, []time.Duration{3000 * ms, 1500 * ms, 3000 * ms, 6000 * ms}},
		"turned away": {websocket.ClosePolicyViolation, []time.Duration{24000 * ms, 45000 * ms, 45000 * ms, 45000 * ms}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			b.rejectAt = 5
			clock := make(waitClock, 64)
			start(t, b, func(l *Link) {
				l.Rand = func() float64 { return 0.5 }
				l.After = clock.After
			})
			for range 5 {
				clock.next(t)
			}
			var got []time.Duration
			for i := range tc.want {
				waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > i }, "it did not come back")
				b.closeSocket(t, tc.code)
				got = append(got, clock.next(t))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("waits = %v, want %v", got, tc.want)
			}
		})
	}
}

// A pong may be sent unasked (RFC 6455, 5.5.3). Counted as an answer, one sent
// right after connecting would keep the waits short for ever.
func TestAPongNobodyAskedForIsNoAnswer(t *testing.T) {
	b := newBackend(t)
	clock := make(waitClock, 8)
	start(t, b, func(l *Link) { l.After = clock.After })

	var got []time.Duration
	for i := range 3 {
		waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > i }, "it did not come back")
		b.sendPong(t, "")
		b.dropSocket(t)
		got = append(got, clock.next(t))
	}
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	if !slices.Equal(got, want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
}

// The real ping, and the answer a server's socket gives it by itself.
func TestAnAnsweredPingCountsAsAWorkingConnection(t *testing.T) {
	b := newBackend(t)
	clock := make(waitClock, 8)
	ponged := make(chan struct{}, 1)
	start(t, b, func(l *Link) {
		l.Rand = func() float64 { return 0.5 }
		l.After = clock.After
		l.PingEvery = 5 * time.Millisecond
		l.Dialer = pongWatch{ponged}
	})

	select {
	case <-ponged:
	case <-time.After(5 * time.Second):
		t.Fatal("no ping was answered")
	}
	// The pong is ahead of the close on the socket, so it is read first.
	b.dropSocket(t)
	if got := clock.next(t); got != 3*time.Second {
		t.Fatalf("wait = %v, want %v", got, 3*time.Second)
	}
}

// pongWatch dials as realDialer does and says when an answer to a ping has
// come off the wire.
type pongWatch struct{ seen chan struct{} }

func (p pongWatch) Dial(url string, h http.Header) (*websocket.Conn, *http.Response, error) {
	d := websocket.Dialer{NetDial: func(network, addr string) (net.Conn, error) {
		c, err := net.Dial(network, addr)
		return watchedConn{c, p.seen}, err
	}}
	return d.Dial(url, h)
}

type watchedConn struct {
	net.Conn
	seen chan struct{}
}

func (c watchedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	// An unmasked pong frame: its opcode, its length and the ping's payload.
	if bytes.Contains(b[:n], append([]byte{0x8a, byte(len(keepalive))}, keepalive...)) {
		select {
		case c.seen <- struct{}{}:
		default:
		}
	}
	return n, err
}

// A server that hands over drops all its machines together, so no one second
// may take more than its share of their first waits.
func TestMachinesDroppedTogetherComeBackSpreadOut(t *testing.T) {
	const machines = 1000
	perSecond := map[time.Duration]int{}
	for i := range machines {
		wait := Resume(func() float64 { return float64(i) / machines })
		if wait < BackoffBase/2 || wait >= BackoffBase/2+ResumeSpread {
			t.Fatalf("wait %v is outside the window", wait)
		}
		perSecond[wait/time.Second]++
	}
	for second, n := range perSecond {
		if n > machines/int(ResumeSpread/time.Second) {
			t.Errorf("%d of %d machines come back in second %d", n, machines, second)
		}
	}
}
