// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

func (ms *membership) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	ms.cancel = cancel
	for _, l := range []struct {
		run   func(context.Context)
		every time.Duration
		wake  <-chan struct{}
	}{{ms.tick, ms.t.Tick, ms.wake}, {ms.lead, ms.t.Tick, nil}, {ms.watch, ms.t.Tick / 10, nil}, {ms.ask, ms.t.Tick, ms.asking}} {
		ms.done.Add(1)
		go func() {
			defer ms.done.Done()
			ticker := time.NewTicker(l.every)
			defer ticker.Stop()
			for {
				l.run(ctx)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				case <-l.wake:
				}
			}
		}()
	}
}

func (ms *membership) Stop() {
	ms.cancel()
	ms.done.Wait()
	ms.dropLock(nil)
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.watchdog.Stop()
	ms.disarmLocked()
}

// Drain beats at once, draining. Until a list without this instance is in
// force, and it fenced, the proxy still sends it its accounts. A list may be
// waiting already, so that is up to two leads and the ticks to read them;
// with the reads failing it fences within one. ctx ends it sooner. With no
// other live instance to take over, it does not wait: no list is published
// without the last one. It asks again every tick, as the others may stop or
// die while it waits.
func (ms *membership) Drain(ctx context.Context) {
	ms.mu.Lock()
	ms.draining.Store(true)
	// The publisher may be at it already: as after a read.
	ms.doubtLocked(ms.now(), ms.unseen())
	ms.mu.Unlock()
	_ = ms.beat(ctx)
	alone := ms.alone(ctx)
	ctx, cancel := context.WithTimeout(ctx, ms.settled())
	defer cancel()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	again := time.NewTicker(ms.t.Tick)
	defer again.Stop()
	for !ms.fenced.Load() {
		if alone {
			zlog.Info().Str("instance", ms.self.ID).Msg("[cluster] no other instance to take over: stopping without waiting for a list")
			return
		}
		select {
		case <-ctx.Done():
			zlog.Warn().Str("instance", ms.self.ID).Msg("[cluster] stopping before a list without this instance is in force")
			return
		case <-again.C:
			alone = ms.alone(ctx)
		case <-poll.C:
		}
	}
}

// alone is whether no other instance is live and staying. A failed read is
// not alone.
func (ms *membership) alone(ctx context.Context) bool {
	seen, err := ms.Instances(ctx)
	return err == nil && !slices.ContainsFunc(seen.Instances, func(i entity.ClusterInstance) bool {
		return i.ID != ms.self.ID && !i.Draining
	})
}

// tick beats and, when the beat lands, judges this instance by the lists.
// Fenced, it first fences again, which sweeps what a request in flight at
// the fence may have left.
func (ms *membership) tick(ctx context.Context) {
	ms.sweep()
	if ms.beat(ctx) != nil {
		return
	}
	if !ms.look(ctx, ms.t.Tick) {
		// The list set aside may have been right, the database's clock having
		// stepped back: read again now, not a tick from now. Once, as a read
		// in the moment of an early fence is set aside again. A beat goes beside
		// it: one after it would be late by a read, with a slow database near
		// FenceAfter.
		var beat sync.WaitGroup
		beat.Go(func() { _ = ms.beat(ctx) })
		ms.look(ctx, ms.t.Tick)
		beat.Wait()
	}
}

// look reads the lists, within limit, and judges this instance by them. It
// is false when judge set them aside.
func (ms *membership) look(ctx context.Context, limit time.Duration) bool {
	sent := ms.now()
	v, err := ms.view(ctx, limit)
	if err != nil {
		zlog.Warn().Err(err).Msg("[cluster] read the live list")
		return true
	}
	if ms.since(sent) >= ms.t.Live {
		// Sent before the machine slept: the lists have gone on since.
		return true
	}
	return ms.judge(v, sent)
}

func (ms *membership) isSilent() bool { return ms.silent != nil && ms.silent() }

// beat records this instance as live, at the database's now(). A beat that
// fails is counted; FenceAfter of them fences the instance.
func (ms *membership) beat(ctx context.Context) error {
	if ms.isSilent() {
		// No beat, and none counted: the watchdog fences.
		return ErrSilent
	}
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	sent := ms.now()
	b, err := ms.write(ctx)
	ms.metrics.Heartbeat(err == nil)
	switch {
	case errors.Is(err, ErrInstanceIDTaken):
		// Its row went stale, and another instance took the id: beat no more
		// over it, and let the watchdog fence this one.
		zlog.Error().Str("instance", ms.self.ID).Msg("[cluster] another live instance took this instance id: fencing; give every instance its own idgen.node (AGENTRQ_NODE_ID)")
		return err
	case err != nil:
		zlog.Warn().Err(err).Msg("[cluster] a heartbeat failed")
		return err
	}
	ms.beaten(b, sent)
	return nil
}
