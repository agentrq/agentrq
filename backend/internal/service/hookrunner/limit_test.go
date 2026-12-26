// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hookrunner

import (
	"context"
	"crypto/sha256"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

func loop(ctx context.Context, s *service) error {
	_, err := s.Handle(ctx, fixtureModule(nil), fixtureManifest, HandleInput{Inputs: map[string]any{"mode": "loop"}})
	return err
}

// A run is ended by the CPU time it used: one that has used none runs on
// until the wall limit, and one that cannot be timed has only that.
func TestARunIsTimedByItsCPU(t *testing.T) {
	for name, clock := range map[string]cpuClock{
		"idle":     func() (func() time.Duration, bool) { return func() time.Duration { return 0 }, true },
		"no clock": func() (func() time.Duration, bool) { return nil, false },
	} {
		t.Run(name, func(t *testing.T) {
			s := newService(t)
			if err := s.Prepare(context.Background(), fixtureModule(nil)); err != nil {
				t.Fatal(err)
			}
			s.cpuClock, s.wallTimeout = clock, 4*runTimeout
			start := time.Now()
			err := loop(context.Background(), s)
			if err == nil || !strings.Contains(err.Error(), "timed out after 1s") || time.Since(start) < s.wallTimeout {
				t.Errorf("err = %v after %s", err, time.Since(start))
			}
		})
	}
	s := newService(t)
	s.cpuClock = func() (func() time.Duration, bool) { return func() time.Duration { return time.Hour }, true }
	if err := loop(context.Background(), s); err == nil || !strings.Contains(err.Error(), "of CPU time") {
		t.Errorf("err = %v", err)
	}
}

func TestARunItsCallerGivesUpSaysSo(t *testing.T) {
	s := newService(t)
	if err := s.Prepare(context.Background(), fixtureModule(nil)); err != nil {
		t.Fatal(err)
	}
	s.cpuClock = func() (func() time.Duration, bool) { return nil, false }
	s.wallTimeout = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	if err := loop(ctx, s); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// The thread's clock counts work and not waiting.
func TestThreadCPUClock(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	used, ok := threadCPUClock()
	if !ok {
		t.Skip("no thread CPU clock here")
	}
	time.Sleep(200 * time.Millisecond)
	if idle := used(); idle > 100*time.Millisecond {
		t.Errorf("sleeping used %s", idle)
	}
	read := make(chan time.Duration)
	deadline := time.Now().Add(20 * time.Second)
	for used() < 20*time.Millisecond && time.Now().Before(deadline) {
	}
	go func() { read <- used() }() // from another thread
	if got := <-read; got < 20*time.Millisecond {
		t.Errorf("another thread reads %s", got)
	}
}

func TestPrepareCompilesOnce(t *testing.T) {
	s := newService(t)
	for range 2 {
		if err := s.Prepare(context.Background(), fixtureModule(nil)); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.entries) != 1 || s.entries[sha256.Sum256(fixture)].Value.(*entry).refs != 0 {
		t.Errorf("entries = %d", len(s.entries))
	}
	var invalid *InvalidModuleError
	bad := Module{SHA256: sha256.Sum256([]byte("x")), Load: func(context.Context) ([]byte, error) { return []byte("x"), nil }}
	if err := s.Prepare(context.Background(), bad); !errors.As(err, &invalid) {
		t.Errorf("err = %v", err)
	}
}
