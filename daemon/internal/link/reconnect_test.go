// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/wire"
)

// fakeClock is the reconnect loop's time: it stands still until a test moves
// it, and each wait it is asked for ends at once and is handed to the test.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits chan time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.waits <- d
	ch := make(chan time.Time, 1)
	ch <- c.Now()
	return ch
}

func (c *fakeClock) wait(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-c.waits:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("the daemon never waited to reconnect")
		return 0
	}
}

func TestTheWaitStartsOverOnlyAfterAConnectionThatStood(t *testing.T) {
	const ms = time.Millisecond
	// With the random part at one half.
	for name, tc := range map[string]struct {
		refused int             // dials refused before the first connection
		after   int             // dials refused after the first drop
		stood   []time.Duration // how long each connection lasts
		want    []time.Duration // every wait, in order
	}{
		"each drop of a good connection is short": {
			stood: []time.Duration{StableAfter, time.Hour, StableAfter},
			want:  []time.Duration{3000 * ms, 3000 * ms, 3000 * ms},
		},
		"a server that drops at once is not hammered": {
			stood: []time.Duration{0, 0, 0, 0},
			want:  []time.Duration{750 * ms, 1500 * ms, 3000 * ms, 6000 * ms},
		},
		"just short of stable still counts as failed": {
			stood: []time.Duration{StableAfter - time.Nanosecond, StableAfter - time.Nanosecond},
			want:  []time.Duration{750 * ms, 1500 * ms},
		},
		"an outage after a good connection backs off": {
			after: 3,
			stood: []time.Duration{time.Minute},
			want:  []time.Duration{3000 * ms, 1500 * ms, 3000 * ms, 6000 * ms},
		},
		"a good connection forgets the failures before it": {
			refused: 4,
			stood:   []time.Duration{time.Minute, 0, 0},
			want:    []time.Duration{750 * ms, 1500 * ms, 3000 * ms, 6000 * ms, 3000 * ms, 1500 * ms, 3000 * ms},
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBackend(t)
			b.rejectAt = tc.refused
			clock := &fakeClock{now: time.Unix(0, 0), waits: make(chan time.Duration, 64)}

			var got []time.Duration
			fake := func(l *Link) {
				l.Rand = func() float64 { return 0.5 }
				l.Now, l.After = clock.Now, clock.After
			}
			start(t, b, fake)
			for range tc.refused {
				got = append(got, clock.wait(t))
			}
			for i, stood := range tc.stood {
				waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) > i }, "it did not come back")
				clock.advance(stood)
				if i == 0 && tc.after > 0 {
					b.refuseNext(tc.after)
				}
				b.dropSocket(t)
				got = append(got, clock.wait(t))
				if i == 0 {
					for range tc.after {
						got = append(got, clock.wait(t))
					}
				}
			}

			if len(got) != len(tc.want) {
				t.Fatalf("waits = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("waits = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// refuseNext makes the backend refuse the next n dials.
func (b *fakeBackend) refuseNext(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rejectAt = b.conns + n
}

// A server that hands over drops all its machines together, so their first
// waits must not fall within one second of each other.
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
