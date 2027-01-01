// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"slices"
	"time"

	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	membersrepo "github.com/agentrq/agentrq/backend/internal/repository/clustermembers"
	zlog "github.com/rs/zerolog/log"
)

// lead tries the members lock, and holding it publishes and cleans up. Any
// error lets go of the lock: the session is dropped, and the lock with it.
func (ms *membership) lead(ctx context.Context) {
	if ms.isSilent() {
		// Another instance publishes the list meanwhile.
		ms.dropLock(nil)
		return
	}
	if ms.lock == nil && !ms.acquire(ctx) {
		return
	}
	if err := ms.publish(ctx); err != nil {
		ms.dropLock(err)
		return
	}
	if time.Since(ms.lastCleanup) < ms.t.Cleanup {
		return
	}
	if err := ms.cleanup(ctx); err != nil {
		ms.dropLock(err)
		return
	}
	ms.lastCleanup = time.Now()
}

// acquire tries the lock on a session of its own. The server ends the
// session, and the lock, once it goes quiet for three ticks, idle or
// mid-transaction, so a holder cut off from the database cannot keep it.
func (ms *membership) acquire(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	lock, err := ms.repo.TryLock(ctx, 3*ms.t.Tick)
	if err != nil || lock == nil {
		return false
	}
	ms.lock = lock
	ms.holding.Store(true)
	ms.lastCleanup = time.Time{}
	ms.metrics.LockHeld(true)
	zlog.Info().Str("instance", ms.self.ID).Msg("[cluster] holding the members lock: this instance publishes the live list")
	return true
}

// dropLock closes the lock's session, which releases the lock.
func (ms *membership) dropLock(err error) {
	if ms.lock == nil {
		return
	}
	ms.lock.Drop()
	ms.lock = nil
	ms.holding.Store(false)
	ms.metrics.LockHeld(false)
	if err != nil {
		zlog.Warn().Err(err).Msg("[cluster] let go of the members lock")
	}
}

// publish adds a list when the live set differs from the newest list. A
// second writer would collide on the epoch, never overwrite. While a list
// waits for its time, no other is published: there is never more than one
// next.
func (ms *membership) publish(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	var (
		inserted  bool
		epoch     int64
		effective time.Time
		members   int
	)
	err := ms.lock.Publish(ctx, func(tx membersrepo.PublishTx) error {
		newest, waiting, err := tx.Newest(ctx)
		if err != nil || waiting {
			return err
		}
		live, err := tx.Live(ctx, ms.t.Live)
		if err != nil {
			return err
		}
		if len(live) == 0 {
			return nil
		}
		if newest != nil {
			published, err := membersrepo.DecodeMembers(newest)
			if err != nil {
				return err
			}
			if slices.Equal(mapper.FromClusterStoredMembersModelToClusterMembersEntity(published), mapper.FromClusterStoredMembersModelToClusterMembersEntity(live)) {
				return nil
			}
		}
		if epoch, effective, err = tx.Insert(ctx, live, ms.t.Lead); err != nil {
			return err
		}
		inserted, members = true, len(live)
		return nil
	})
	if err != nil || !inserted {
		return err
	}
	ms.metrics.Published()
	zlog.Info().Int64("epoch", epoch).Time("effective_at", effective).Int("members", members).Msg("[cluster] published a live list")
	return nil
}

// cleanup deletes the beats older than Stale and the lists before the one
// in force.
func (ms *membership) cleanup(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	return ms.lock.Cleanup(ctx, ms.t.Stale)
}
