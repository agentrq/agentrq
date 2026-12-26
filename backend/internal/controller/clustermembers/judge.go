// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"
)

// judge fences this instance when the list in force leaves it out, and
// unfences it when it names it. When the waiting list changes that, a timer
// does it at that list's time, measured from the database's now: one that
// fences fires at the switch or before it, less took, the read's own time;
// one that unfences fires at the switch or after it, never before. So an
// account's old owner always stops before its new one starts.
func (ms *membership) judge(v entity.ClusterMembers, took time.Duration) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if v.Next != nil && v.Next.EffectiveAt.Equal(ms.switched) && v.Next.EffectiveAt.Sub(v.Now) <= 2*ms.t.Tick {
		// Read before the switch, and judged by, it would undo it. A fence
		// comes ahead of the list's time by one read, and this read was sent
		// up to another before that: a tick each, their timeout. Known by its
		// time, as a failover that lost a list gives its epoch to another.
		return
	}
	listed := v.Current.Has(ms.self)
	if listed {
		ms.unfenceLocked()
	} else {
		ms.fenceLocked(FenceNotListed)
	}
	if v.Next == nil || v.Next.Has(ms.self) == listed {
		ms.disarmLocked()
		return
	}
	epoch, at := v.Next.Epoch, v.Next.EffectiveAt
	if ms.armed == epoch && ms.armedAt.Equal(at) {
		return
	}
	ms.disarmLocked()
	ms.armed, ms.armedAt = epoch, at
	wait := v.Next.EffectiveAt.Sub(v.Now)
	if listed {
		wait -= took
	}
	ms.switchAt = time.AfterFunc(max(wait, 0), func() {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		if ms.armed != epoch || !ms.armedAt.Equal(at) {
			return
		}
		ms.armed, ms.switched = 0, at
		if listed {
			ms.fenceLocked(FenceNotListed)
		} else {
			ms.unfenceLocked()
		}
	})
}

func (ms *membership) disarmLocked() {
	if ms.switchAt != nil {
		ms.switchAt.Stop()
	}
	ms.armed, ms.switchAt = 0, nil
}

// fence is the heartbeat watchdog's: it also disarms a switch, so a timer
// armed to unfence never does while the beats fail. Only a read after a
// beat that lands unfences again.
func (ms *membership) fence(reason string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.disarmLocked()
	ms.fenceLocked(reason)
}

// sweep fences again while fenced, under mu: a switch that unfenced between
// the check and the fence would leave the fencer closed for good.
func (ms *membership) sweep() {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if ms.fenced.Load() {
		ms.fencer.Fence()
	}
}

// fenceLocked sets fenced last, as unfenceLocked does: who reads it without
// mu, as Drain does, finds the fencer already switched.
func (ms *membership) fenceLocked(reason string) {
	if ms.fenced.Load() {
		return
	}
	ms.fencer.Fence()
	ms.metrics.Fence(reason)
	ms.fenced.Store(true)
	zlog.Warn().Str("reason", reason).Str("instance", ms.self.ID).Msg("[cluster] fenced: this instance stops serving its accounts")
}

func (ms *membership) unfenceLocked() {
	if !ms.fenced.Load() {
		return
	}
	ms.fencer.Unfence()
	ms.metrics.FencedNow(false)
	ms.fenced.Store(false)
	zlog.Info().Str("instance", ms.self.ID).Msg("[cluster] in the list in force: this instance serves its accounts")
}
