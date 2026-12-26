// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

import (
	"context"
	"errors"
	"sync"
	"time"

	zlog "github.com/rs/zerolog/log"
)

func (ms *membership) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	ms.cancel = cancel
	for _, loop := range []func(context.Context){ms.tick, ms.lead} {
		ms.done.Add(1)
		go func() {
			defer ms.done.Done()
			ticker := time.NewTicker(ms.t.Tick)
			defer ticker.Stop()
			for {
				loop(ctx)
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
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
// ctx ends it sooner.
func (ms *membership) Drain(ctx context.Context) {
	ms.draining.Store(true)
	_ = ms.beat(ctx)
	ctx, cancel := context.WithTimeout(ctx, 2*ms.t.Lead+3*ms.t.Tick)
	defer cancel()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for !ms.fenced.Load() {
		select {
		case <-ctx.Done():
			zlog.Warn().Str("instance", ms.self.ID).Msg("[cluster] stopping before a list without this instance is in force")
			return
		case <-poll.C:
		}
	}
}

// tick beats and, when the beat lands, judges this instance by the lists.
// Fenced, it first fences again, which sweeps what a request in flight at
// the fence may have left.
func (ms *membership) tick(ctx context.Context) {
	ms.sweep()
	if ms.beat(ctx) != nil {
		return
	}
	if !ms.look(ctx) {
		// The list set aside may have been right, the database's clock having
		// stepped back: read again now, not a tick from now. Once, as a read
		// in the moment of an early fence is set aside again. A beat goes beside
		// it: one after it would be late by a read, with a slow database near
		// FenceAfter.
		var beat sync.WaitGroup
		beat.Go(func() { _ = ms.beat(ctx) })
		ms.look(ctx)
		beat.Wait()
	}
}

// look reads the lists and judges this instance by them. It is false when
// judge set them aside.
func (ms *membership) look(ctx context.Context) bool {
	sent := time.Now()
	v, err := ms.Members(ctx)
	if err != nil {
		zlog.Warn().Err(err).Msg("[cluster] read the live list")
		return true
	}
	return ms.judge(v, sent)
}

// beat records this instance as live, at the database's now(). A beat that
// fails is counted; FenceAfter of them fences the instance.
func (ms *membership) beat(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ms.t.Tick)
	defer cancel()
	err := ms.write(ctx)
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
	ms.mu.Lock()
	ms.watchdog.Reset(ms.t.FenceAfter)
	ms.mu.Unlock()
	return nil
}
