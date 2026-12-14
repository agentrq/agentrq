// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package ownedaccounts

import (
	"sync"
	"testing"
)

func TestRecordOwnsRelease(t *testing.T) {
	s := New(nil)
	if s.Owns(42) || s.Len() != 0 {
		t.Fatal("a new set owns something")
	}
	s.Record(42)
	s.Record(42)
	s.Record(7)
	if !s.Owns(42) || !s.Owns(7) || s.Owns(8) || s.Len() != 2 {
		t.Errorf("after records: owns 42 %v, 7 %v, 8 %v, len %d", s.Owns(42), s.Owns(7), s.Owns(8), s.Len())
	}
	s.Release(42)
	s.Release(99)
	if s.Owns(42) || !s.Owns(7) || s.Len() != 1 {
		t.Errorf("after release: owns 42 %v, 7 %v, len %d", s.Owns(42), s.Owns(7), s.Len())
	}
}

func TestConcurrentUse(t *testing.T) {
	s := New(nil)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 1000 {
				a := int64(j%50 + 1)
				s.Record(a)
				_ = s.Owns(a)
				if i == 0 && j%7 == 0 {
					s.Release(a)
				}
				_ = s.Len()
			}
		}()
	}
	wg.Wait()
	if s.Len() > 50 {
		t.Errorf("len %d", s.Len())
	}
}

// onJoin runs once per join: not for an account already in the set, again
// after a release, and once when many first requests race.
func TestOnJoin(t *testing.T) {
	var mu sync.Mutex
	joins := map[int64]int{}
	s := New(func(a int64) {
		mu.Lock()
		defer mu.Unlock()
		joins[a]++
	})
	s.Record(42)
	s.Record(42)
	s.Release(42)
	s.Record(42)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Record(7)
		}()
	}
	wg.Wait()
	if joins[42] != 2 || joins[7] != 1 || len(joins) != 2 {
		t.Errorf("joins %v, want 42 twice and 7 once", joins)
	}
}

func TestParseAccount(t *testing.T) {
	for in, want := range map[string]int64{"1": 1, "42": 42, "9223372036854775807": 9223372036854775807} {
		if got, ok := ParseAccount(in); !ok || got != want {
			t.Errorf("%q = %d, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "0", "-1", "+1", " 1", "1a", "0x10", "9223372036854775808", "12345678901234567890"} {
		if got, ok := ParseAccount(in); ok {
			t.Errorf("%q read as %d", in, got)
		}
	}
}

func TestFenceEmptiesTheSetUntilUnfence(t *testing.T) {
	joins := 0
	s := New(func(int64) { joins++ })
	s.Record(42)
	s.Record(7)
	dropped := s.Fence()
	if len(dropped) != 2 || s.Len() != 0 || s.Owns(42) {
		t.Fatalf("fenced: dropped %v, len %d", dropped, s.Len())
	}
	s.Record(42)
	if s.Owns(42) || s.Len() != 0 || joins != 2 {
		t.Errorf("a fenced set recorded: owns %v, len %d, joins %d", s.Owns(42), s.Len(), joins)
	}
	if again := s.Fence(); len(again) != 0 {
		t.Errorf("a second fence dropped %v", again)
	}
	s.Unfence()
	s.Record(42)
	if !s.Owns(42) || joins != 3 {
		t.Errorf("after unfence: owns %v, joins %d", s.Owns(42), joins)
	}
}
