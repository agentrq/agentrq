// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"errors"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
)

// oneSession is a supervisor with one session on a terminal set up by with.
func oneSession(t *testing.T, with func(*fakePTY)) (*Supervisor, *Session, *fakePTY) {
	t.Helper()
	tty := newFakePTY()
	with(tty)
	s := New(func(context.Context, pty.Spec) (pty.Session, error) { return tty, nil }, 4, 4)
	s.killGrace = 20 * time.Millisecond
	sess, err := s.Start(t.Context(), "", Request{ID: 1, Kind: KindClaudeCode, Dir: t.TempDir(),
		Params: Params{Workspace: "w", ServerName: "agentrq-w"}, MCPURL: "https://mcp.example.com/?token=t"})
	if err != nil {
		t.Fatal(err)
	}
	return s, sess, tty
}

func (f *fakePTY) sent() ([]bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.signals), f.closed
}

func TestAProgramThatLeavesWhenAskedIsNotForced(t *testing.T) {
	s, sess, tty := oneSession(t, func(*fakePTY) {})
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := sess.State(); state != StateKilled {
		t.Errorf("state = %s, want killed", state)
	}
	// Asked, then only what it left behind is swept, and the terminal closed.
	signals, closed := tty.sent()
	if !slices.Equal(signals, []bool{false, true}) || !closed {
		t.Errorf("signals = %v, closed = %v", signals, closed)
	}
}

func TestAProgramThatIgnoresTheHangUpIsKilled(t *testing.T) {
	s, sess, tty := oneSession(t, func(f *fakePTY) { f.deaf = true })
	start := time.Now()
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < s.killGrace {
		t.Error("forced before it had its grace")
	}
	if state, _, _ := sess.State(); state != StateKilled {
		t.Errorf("state = %s, want killed", state)
	}
	if signals, _ := tty.sent(); !slices.Equal(signals, []bool{false, true, true}) {
		t.Errorf("signals = %v", signals)
	}
}

func TestAProgramThatMayNotBeKilledStaysAsItWas(t *testing.T) {
	s, sess, tty := oneSession(t, func(f *fakePTY) { f.refused = syscall.EACCES })

	err := s.Kill(1)
	if !errors.Is(err, ErrStillRunning) || !errors.Is(err, syscall.EACCES) {
		t.Fatalf("Kill = %v, want still running and why", err)
	}
	if state, _, _ := sess.State(); state != StateRunning {
		t.Errorf("state = %s, want running", state)
	}
	if got := s.Running(""); !slices.Equal(got, []uint64{1}) {
		t.Errorf("Running = %v, want it listed", got)
	}
	if _, closed := tty.sent(); closed {
		t.Error("the terminal was closed on a program that is still there")
	}
	if err := s.Forget(1); err == nil {
		t.Error("a running session was forgotten")
	}
	// Stop may be asked again, and an end that comes later counts as the stop.
	tty.exit(0, nil)
	<-sess.Ended()
	if state, _, _ := sess.State(); state != StateKilled {
		t.Errorf("state after it left = %s, want killed", state)
	}
	if err := s.Kill(1); err != nil {
		t.Errorf("Kill of an ended session: %v", err)
	}
}

func TestAProgramThatSurvivesAKillIsReported(t *testing.T) {
	s, sess, tty := oneSession(t, func(*fakePTY) {})
	tty.blockWait(t)
	if err := s.Kill(1); !errors.Is(err, errDidNotEnd) {
		t.Fatalf("Kill = %v", err)
	}
	if state, _, _ := sess.State(); state != StateRunning {
		t.Errorf("state = %s, want running", state)
	}
}

func TestAStopWhileTheProgramIsSpawnedStopsIt(t *testing.T) {
	tty := newFakePTY()
	var s *Supervisor
	s = New(func(context.Context, pty.Spec) (pty.Session, error) {
		if err := s.Kill(1); err != nil {
			t.Error(err)
		}
		return tty, nil
	}, 4, 4)
	_, err := s.Start(t.Context(), "", Request{ID: 1, Kind: KindClaudeCode, Dir: t.TempDir(),
		Params: Params{Workspace: "w", ServerName: "agentrq-w"}, MCPURL: "https://mcp.example.com/?token=t"})
	if !errors.Is(err, ErrStoppedWhileStarting) {
		t.Fatalf("Start = %v", err)
	}
	if _, closed := tty.sent(); !closed || s.Count() != 0 {
		t.Errorf("closed = %v, sessions = %d", closed, s.Count())
	}
}

func TestShutdownAndHandOverSayWhichWouldNotStop(t *testing.T) {
	s, _, _ := oneSession(t, func(f *fakePTY) { f.refused = syscall.EACCES })
	if got := s.StopAll(t.Context(), 40*time.Millisecond); len(got) != 0 {
		t.Errorf("StopAll = %v, want nothing stopped", got)
	}

	s, sess, _ := oneSession(t, func(f *fakePTY) { f.refused = syscall.EACCES })
	live, stuck := s.HandOver(t.Context(), 40*time.Millisecond)
	if len(live) != 1 || !errors.Is(stuck[1], syscall.EACCES) {
		t.Fatalf("HandOver = %v, %v", live, stuck)
	}
	// It is not coming back: it never left, and its end is news.
	if sess.HandedOver() {
		t.Error("still marked as handed over")
	}
	if got := s.Running(""); !slices.Equal(got, []uint64{1}) {
		t.Errorf("Running = %v, want it listed once", got)
	}
}
