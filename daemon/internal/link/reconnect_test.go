// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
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

// answerKeepalive sends the pong a server sends back for the daemon's ping. It
// is read before anything that follows it on the socket, a close included.
func (b *fakeBackend) answerKeepalive(t *testing.T) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	ws := b.sockets[len(b.sockets)-1]
	if err := ws.WriteControl(websocket.PongMessage, nil, time.Now().Add(5*time.Second)); err != nil {
		t.Fatalf("pong: %v", err)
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
					b.answerKeepalive(t)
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
