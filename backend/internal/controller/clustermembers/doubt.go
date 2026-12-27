// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/bootclock"
)

// stamp is a moment on two clocks: Go's, which stands still while the machine
// is suspended, and the one since boot, which does not. Neither moves when
// the wall clock is set: a healthy instance must not close for that.
type stamp struct {
	mono time.Time
	boot time.Duration
}

func (ms *membership) now() stamp {
	boot := ms.boot
	if boot == nil {
		boot = bootclock.Since
	}
	return stamp{time.Now(), boot()}
}

// since is the longer of what the two clocks say has passed.
func (ms *membership) since(s stamp) time.Duration {
	now := ms.now()
	return max(now.mono.Sub(s.mono), now.boot-s.boot)
}

// doubt is that a list that leaves this instance out may be stored, in force
// at the earliest within after from. Only a read tells: reads that fail do
// not fence by themselves, as an instance whose beats never went stale is in
// every list.
type doubt struct {
	from   stamp
	within time.Duration
	// raised is when the beat that raised it was answered: from then on its
	// row is live again, and no new list leaves it out. Time alone never
	// settles a doubt, though: a publisher that cannot use the lists either
	// leaves the one without this instance in force.
	raised stamp
}

// beaten takes a beat that was answered. When the publisher may have found
// this instance's row stale or gone since the beat answered before it, that
// raises a doubt.
func (ms *membership) beaten(b entity.ClusterBeat, sent stamp) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	took := ms.since(sent)
	if took >= ms.t.Live {
		// Sent before the machine slept: its row is stale by now.
		return
	}
	ms.lapsed = false
	gone := !b.StartedAt.Equal(ms.last.StartedAt)
	// The row's age when this beat replaced it, by the database's clock and
	// by this process's, each up to the answer: the commit is in between.
	aged, passed := b.SeenAt.Sub(ms.last.SeenAt)+took, ms.since(ms.lastSent)
	if gone || max(aged, passed) >= ms.t.Live {
		within := ms.t.Lead
		if !gone {
			// No list left it out before Live had passed, less what the
			// database's clock may have gained on this one.
			within += max(ms.t.Live-max(aged-passed, 0), 0)
		}
		ms.doubtLocked(ms.lastSent, within)
	}
	ms.last, ms.lastSent, ms.lastBack = b, sent, ms.now()
	ms.watchdog.Reset(ms.t.FenceAfter)
}

// doubtLocked raises a doubt, or raises it again, keeping the earlier time.
func (ms *membership) doubtLocked(from stamp, within time.Duration) {
	left := within - ms.since(from)
	if d := ms.doubt; d != nil && d.within-ms.since(d.from) < left {
		from, within = d.from, d.within
	}
	ms.doubt = &doubt{from: from, within: within, raised: ms.now()}
	signal(ms.asking)
}

// ask reads the lists while there is a doubt, beside the ticks, and waits
// longer than they do: a database too slow for them would fence otherwise.
// One read does not wait for another, as there may be time for no second.
func (ms *membership) ask(ctx context.Context) {
	ms.mu.Lock()
	doubted := ms.doubt != nil
	ms.mu.Unlock()
	if doubted {
		ms.done.Go(func() { ms.look(ctx, ms.t.Live) })
	}
}

// signal wakes a loop, now or once it is done with its turn.
func signal(loop chan struct{}) {
	select {
	case loop <- struct{}{}:
	default:
	}
}

// readLocked settles a doubt by a read of the lists. While this instance
// drains, a list without it is always to come. A read sent within a tick of
// the doubt may have missed a list still being stored.
func (ms *membership) readLocked(sent stamp) {
	ms.readSent = sent
	switch {
	case ms.draining.Load():
		ms.doubt = &doubt{from: sent, within: ms.unseen(), raised: sent}
	case ms.doubt != nil && sent.mono.Sub(ms.doubt.raised.mono) < ms.t.Tick:
		ms.doubt.from, ms.doubt.within = sent, ms.unseen()
	default:
		ms.doubt = nil
	}
}

// watch fences when time alone says so, on both clocks: the timers stand
// still while the machine is suspended. It runs ten times a tick, so it acts
// on a doubt two turns ahead.
func (ms *membership) watch(context.Context) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	fenced := ms.fenced.Load()
	switch {
	case ms.since(ms.lastBack) >= ms.t.FenceAfter:
		// Fenced too: a switch armed to unfence must not.
		ms.lapseLocked()
		if !fenced {
			// Suspended, most likely: ask the database now, not at the next tick.
			signal(ms.wake)
		}
	case fenced:
	case ms.leaving && ms.since(ms.armedSent) >= ms.armedFor:
		ms.switchLocked()
	case ms.overdueLocked():
		ms.disarmLocked()
		ms.fenceLocked(FenceUnread)
	}
}

// overdueLocked is whether a list that leaves this instance out may be in
// force by now, or before watch's next turns.
func (ms *membership) overdueLocked() bool {
	return ms.doubt != nil && ms.since(ms.doubt.from) >= ms.doubt.within-ms.t.Tick/5
}

// unseen is how long after a read was sent a list it did not show may be in
// force, at the earliest. A list's time counts from when its transaction
// began, up to a tick before a read could see it.
func (ms *membership) unseen() time.Duration { return ms.t.Lead - ms.t.Tick }

// settled is how long a change of the live set may take to be in force: a
// list may wait already, so two leads, and the ticks to publish and read.
func (ms *membership) settled() time.Duration { return 2*ms.t.Lead + 3*ms.t.Tick }
