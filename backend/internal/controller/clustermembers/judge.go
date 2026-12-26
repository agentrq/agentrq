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
// fences fires at the switch or before it, less the time since the read was
// sent; one that unfences fires at the switch or after it, never before. So
// an account's old owner always stops before its new one starts. It is false
// when v was set aside, as it would have undone a switch.
func (ms *membership) judge(v entity.ClusterMembers, sent time.Time) bool {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	// Under the lock, so that waiting for it does not make a fence late.
	took := time.Since(sent)
	if v.Next != nil && v.Next.EffectiveAt.Equal(ms.switched) &&
		(sent.Before(ms.switchedAt) || v.Next.EffectiveAt.Sub(v.Now) <= ms.early) {
		// Judged by, it would undo the switch: it was sent before it, or in
		// the moment a fence came ahead of the list's time. Any other read
		// that shows the list waiting has a database clock behind the
		// timer's, and is judged, as every instance's is. Known by its time,
		// as a failover that lost a list gives its epoch to another.
		return false
	}
	listed := v.Current.Has(ms.self)
	if listed {
		ms.unfenceLocked()
	} else {
		ms.fenceLocked(FenceNotListed)
	}
	if v.Next == nil || v.Next.Has(ms.self) == listed {
		ms.disarmLocked()
		return true
	}
	epoch, at := v.Next.Epoch, v.Next.EffectiveAt
	if ms.armed == epoch && ms.armedAt.Equal(at) {
		return true
	}
	ms.disarmLocked()
	ms.armed, ms.armedAt = epoch, at
	wait, early := v.Next.EffectiveAt.Sub(v.Now), time.Duration(0)
	if listed {
		wait, early = wait-took, took
	}
	ms.switchAt = time.AfterFunc(max(wait, 0), func() {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		if ms.armed != epoch || !ms.armedAt.Equal(at) {
			return
		}
		ms.armed, ms.switched, ms.switchedAt, ms.early = 0, at, time.Now(), early
		if listed {
			ms.fenceLocked(FenceNotListed)
		} else {
			ms.unfenceLocked()
		}
	})
	return true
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
