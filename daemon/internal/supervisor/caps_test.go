// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

// limited is a supervisor whose server lets "work" run limit agents.
func limited(st *recordingStarter, limit int) *Supervisor {
	s := New(st.start)
	s.SetServerLimit("work", limit)
	return s
}

// The server's limit is what refuses a launch, and only for its own profile.
func TestTheServersLimitIsWhatRefuses(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start)
	if !s.SetServerLimit("work", 3) {
		t.Fatal("a first limit from the server changed nothing")
	}
	for i := uint64(1); i <= 3; i++ {
		if _, err := s.Start(t.Context(), "work", claudeRequest(t, i)); err != nil {
			t.Fatalf("start %d under the server's limit of 3: %v", i, err)
		}
	}
	_, err := s.Start(t.Context(), "work", claudeRequest(t, 4))
	if !errors.Is(err, ErrAtCapacity) || !strings.Contains(err.Error(), "the limit is 3") {
		t.Errorf("a fourth start under the server's 3: %v, want ErrAtCapacity naming 3", err)
	}
	// Another account's agents neither count here nor are held by it.
	s.SetServerLimit("personal", 1)
	if _, err := s.Start(t.Context(), "personal", claudeRequest(t, 5)); err != nil {
		t.Errorf("another profile's first start under its own limit of 1: %v", err)
	}
	// Lowered while running: nothing is stopped, the next one is refused.
	s.SetServerLimit("work", 2)
	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 7)); !errors.Is(err, ErrAtCapacity) || !strings.Contains(err.Error(), "the limit is 2") {
		t.Errorf("a start after the server lowered its limit to 2: %v, want ErrAtCapacity naming 2", err)
	}
	if n := len(s.Running("work")); n != 3 {
		t.Errorf("%d sessions still running after the limit fell, want the 3 that were", n)
	}
	// 0 is no cap.
	s.SetServerLimit("work", 0)
	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 8)); err != nil {
		t.Errorf("a start with no cap from the server: %v", err)
	}
}

// The daemon has no cap of its own, for an account or the whole machine: it
// held at 8 and 16 before, whatever the server allowed.
func TestTheDaemonHasNoCapOfItsOwn(t *testing.T) {
	for name, tc := range map[string]struct {
		limits map[string]int
		starts map[string]int
	}{
		"nothing sent, as by an old server":  {nil, map[string]int{"work": 20}},
		"a server limit above 16":            {map[string]int{"work": 20}, map[string]int{"work": 20}},
		"two accounts, each under its limit": {map[string]int{"work": 12, "personal": 12}, map[string]int{"work": 12, "personal": 12}},
	} {
		t.Run(name, func(t *testing.T) {
			s := New((&recordingStarter{}).start)
			for profile, n := range tc.limits {
				s.SetServerLimit(profile, n)
			}
			id := uint64(0)
			for profile, n := range tc.starts {
				for i := 1; i <= n; i++ {
					id++
					if _, err := s.Start(t.Context(), profile, claudeRequest(t, id)); err != nil {
						t.Fatalf("start %d for %q, %d on the machine: %v", i, profile, id, err)
					}
				}
			}
			for profile := range tc.limits {
				if _, err := s.Start(t.Context(), profile, claudeRequest(t, 100)); !errors.Is(err, ErrAtCapacity) {
					t.Errorf("a start for %q past its server's limit: %v, want ErrAtCapacity", profile, err)
				}
			}
		})
	}
}

// Launches the server let through together, as two of its instances can, are
// taken one at a time here: exactly the limit start.
func TestLaunchesAtOnceStopAtTheServersLimit(t *testing.T) {
	s := limited(&recordingStarter{}, 5)
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		req := claudeRequest(t, uint64(i+1))
		wg.Go(func() { _, errs[i] = s.Start(t.Context(), "work", req) })
	}
	wg.Wait()
	started := 0
	for _, err := range errs {
		switch {
		case err == nil:
			started++
		case !errors.Is(err, ErrAtCapacity):
			t.Errorf("a refused start: %v, want ErrAtCapacity", err)
		}
	}
	if n := len(s.Running("work")); started != 5 || n != 5 {
		t.Errorf("%d of 20 started at once and %d run, want 5, the server's limit", started, n)
	}
}

// SetServerLimit says whether anything changed, so the daemon reports only a
// change, and refuses a negative, which no server sends.
func TestSetServerLimitReportsAChange(t *testing.T) {
	s := New(nil)
	if got, sent := s.ServerLimit("work"); got != 0 || sent {
		t.Errorf("limit before the server's = %d, %v; want none sent", got, sent)
	}
	for _, tc := range []struct {
		limit int
		want  bool
	}{{24, true}, {24, false}, {0, true}, {0, false}, {-1, false}, {5, true}} {
		if got := s.SetServerLimit("work", tc.limit); got != tc.want {
			t.Errorf("SetServerLimit(%d) = %v, want %v", tc.limit, got, tc.want)
		}
	}
	if got, sent := s.ServerLimit("work"); got != 5 || !sent {
		t.Errorf("limit after the server's 24, 0, -1 and 5 = %d, %v; want 5", got, sent)
	}
	if got := New(nil).SetServerLimit("work", 0); !got {
		t.Error("a first limit of 0, no cap, was not a change")
	}
}

// An agent coming back after a restart is not refused by the limit, which
// stops new agents, never running ones. It still counts, so the next new one
// is refused.
func TestARestoredSessionIsNotRefusedByTheLimit(t *testing.T) {
	s := limited(&recordingStarter{}, 1)
	for i := uint64(1); i <= 3; i++ {
		req := claudeRequest(t, i)
		req.Restored = true
		if _, err := s.Start(t.Context(), "work", req); err != nil {
			t.Fatalf("restoring session %d past a limit of 1: %v", i, err)
		}
	}
	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 4)); !errors.Is(err, ErrAtCapacity) {
		t.Errorf("a new start beside 3 restored sessions under a limit of 1: %v, want ErrAtCapacity", err)
	}
}
