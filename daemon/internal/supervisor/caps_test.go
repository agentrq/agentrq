// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"errors"
	"strings"
	"testing"
)

// The server's limit is what refuses a launch once it is sent, past a lower
// flag and short of a higher one, and only for its own profile.
func TestTheServersLimitIsWhatRefuses(t *testing.T) {
	st := &recordingStarter{}
	s := NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 1, From: "flag"}, Profiles: []string{"work", "personal"}})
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
	// The other profile's server sent nothing: the flag's 1 holds it.
	if _, err := s.Start(t.Context(), "personal", claudeRequest(t, 5)); err != nil {
		t.Fatalf("the first start for a profile with no server limit: %v", err)
	}
	if _, err := s.Start(t.Context(), "personal", claudeRequest(t, 6)); !errors.Is(err, ErrAtCapacity) {
		t.Errorf("a second start under the flag's 1: %v, want ErrAtCapacity", err)
	}
	// Lowered while running: nothing is stopped, the next one is refused.
	s.SetServerLimit("work", 2)
	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 7)); !errors.Is(err, ErrAtCapacity) || !strings.Contains(err.Error(), "the limit is 2") {
		t.Errorf("a start after the server lowered its limit to 2: %v, want ErrAtCapacity naming 2", err)
	}
	if n := len(s.Running("work")); n != 3 {
		t.Errorf("%d sessions still running after the limit fell, want the 3 that were", n)
	}
}

// The automatic machine cap follows the largest per-profile cap in force, so
// a server limit of 24 is not stopped at 16; it refuses past its own number,
// and no cap anywhere is no machine cap.
func TestTheAutomaticMachineCap(t *testing.T) {
	st := &recordingStarter{}
	s := NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 2, From: "default"}, Profiles: []string{"work", "personal"}})
	if _, got := s.Caps("work"); got != (Cap{Limit: AutoMachineFloor, From: "auto"}) {
		t.Errorf("machine cap before any server limit = %+v, want the floor, %d", got, AutoMachineFloor)
	}
	s.SetServerLimit("work", 24)
	s.SetServerLimit("personal", 3)
	if _, got := s.Caps("personal"); got != (Cap{Limit: 24, From: "auto"}) {
		t.Errorf("machine cap with server limits 24 and 3 = %+v, want 24", got)
	}
	s.SetServerLimit("personal", 0)
	if _, got := s.Caps("work"); got != (Cap{Limit: 0, From: "auto"}) {
		t.Errorf("machine cap with one profile uncapped = %+v, want no cap", got)
	}

	// With no profiles named, the daemon's own cap counts, and so does any
	// profile its server sent a limit for.
	s = NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 20, From: "env"}})
	if _, got := s.Caps("work"); got != (Cap{Limit: 20, From: "auto"}) {
		t.Errorf("machine cap with AGENTRQD_MAX_PER_PROFILE=20 and no profiles named = %+v, want 20", got)
	}
	s.SetServerLimit("work", 30)
	if _, got := s.Caps("work"); got != (Cap{Limit: 30, From: "auto"}) {
		t.Errorf("machine cap with a server limit of 30 for a profile not named = %+v, want 30", got)
	}

	// Refused at the automatic cap, across profiles: the server's 17 lifts
	// it past the floor, and no further.
	s = NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 1, From: "flag"}, Profiles: []string{"work", "personal"}})
	s.SetServerLimit("work", 17)
	s.SetServerLimit("personal", 17)
	for i := uint64(1); i <= 17; i++ {
		profile := "work"
		if i > 16 {
			profile = "personal"
		}
		if _, err := s.Start(t.Context(), profile, claudeRequest(t, i)); err != nil {
			t.Fatalf("start %d under an automatic machine cap of 17: %v", i, err)
		}
	}
	_, err := s.Start(t.Context(), "personal", claudeRequest(t, 18))
	if !errors.Is(err, ErrAtCapacity) || !strings.Contains(err.Error(), "17 already running on this machine, and the limit is 17") {
		t.Errorf("an 18th start under an automatic machine cap of 17: %v, want the machine's refusal", err)
	}
}

// An explicit machine cap stays, whatever the servers send.
func TestAnExplicitMachineCapHoldsTheServersLimit(t *testing.T) {
	st := &recordingStarter{}
	s := NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 8, From: "default"}, PerMachine: &Cap{Limit: 2, From: "env"}})
	s.SetServerLimit("work", 24)
	for i := uint64(1); i <= 2; i++ {
		if _, err := s.Start(t.Context(), "work", claudeRequest(t, i)); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	_, err := s.Start(t.Context(), "work", claudeRequest(t, 3))
	if !errors.Is(err, ErrAtCapacity) || !strings.Contains(err.Error(), "on this machine, and the limit is 2") {
		t.Errorf("a third start under AGENTRQD_MAX_PER_MACHINE=2: %v, want the machine's refusal", err)
	}
}

// SetServerLimit says whether anything changed, so the daemon reports only a
// change, and refuses a negative, which no server sends.
func TestSetServerLimitReportsAChange(t *testing.T) {
	s := New(nil, 8, 0)
	for _, tc := range []struct {
		limit int
		want  bool
	}{{24, true}, {24, false}, {0, true}, {0, false}, {-1, false}, {5, true}} {
		if got := s.SetServerLimit("work", tc.limit); got != tc.want {
			t.Errorf("SetServerLimit(%d) = %v, want %v", tc.limit, got, tc.want)
		}
	}
	if got, _ := s.Caps("work"); got != (Cap{Limit: 5, From: "server"}) {
		t.Errorf("cap after the server's 24, 0, -1 and 5 = %+v, want 5 from the server", got)
	}
}

// An agent coming back after a restart is not refused by the caps: they stop
// new agents, never running ones, and the restores run before the server's
// limit arrives. It still counts, so the next new one is refused.
func TestARestoredSessionIsNotRefusedByTheCaps(t *testing.T) {
	st := &recordingStarter{}
	s := NewWithCaps(st.start, Caps{PerProfile: Cap{Limit: 1, From: "default"}, PerMachine: &Cap{Limit: 2, From: "flag"}})
	for i := uint64(1); i <= 3; i++ {
		req := claudeRequest(t, i)
		req.Restored = true
		if _, err := s.Start(t.Context(), "work", req); err != nil {
			t.Fatalf("restoring session %d past a per-profile cap of 1 and a machine cap of 2: %v", i, err)
		}
	}
	if _, err := s.Start(t.Context(), "work", claudeRequest(t, 4)); !errors.Is(err, ErrAtCapacity) {
		t.Errorf("a new start beside 3 restored sessions under a cap of 1: %v, want ErrAtCapacity", err)
	}
}
