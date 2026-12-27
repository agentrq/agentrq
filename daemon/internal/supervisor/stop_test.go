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

// spawning starts a session that is stopped while its program is spawned.
func spawning(t *testing.T, tty *fakePTY) (*Supervisor, error, error) {
	t.Helper()
	var s *Supervisor
	killed := make(chan error, 1)
	s = New(func(context.Context, pty.Spec) (pty.Session, error) {
		go func() { killed <- s.Kill(1) }()
		sess, _ := s.Get(1)
		for state, _, _ := sess.State(); state != StateKilled; state, _, _ = sess.State() {
			time.Sleep(time.Millisecond)
		}
		return tty, nil
	}, 4, 4)
	s.killGrace = 200 * time.Millisecond
	_, err := s.Start(t.Context(), "", Request{ID: 1, Kind: KindClaudeCode, Dir: t.TempDir(),
		Params: Params{Workspace: "w", ServerName: "agentrq-w"}, MCPURL: "https://mcp.example.com/?token=t"})
	return s, err, <-killed
}

func TestAStopWhileTheProgramIsSpawnedStopsIt(t *testing.T) {
	tty := newFakePTY()
	s, err, killErr := spawning(t, tty)
	if !errors.Is(err, ErrStoppedWhileStarting) || killErr != nil {
		t.Fatalf("Start = %v, Kill = %v", err, killErr)
	}
	if _, closed := tty.sent(); !closed || s.Count() != 0 {
		t.Errorf("closed = %v, sessions = %d", closed, s.Count())
	}
}

func TestAStopWhileSpawningIsNotAnsweredForAProgramThatStays(t *testing.T) {
	tty := newFakePTY()
	tty.refused = syscall.EACCES
	s, err, killErr := spawning(t, tty)
	if err != nil || !errors.Is(killErr, ErrStillRunning) {
		t.Fatalf("Start = %v, Kill = %v", err, killErr)
	}
	if got := s.Running(""); !slices.Equal(got, []uint64{1}) {
		t.Errorf("Running = %v, want it listed", got)
	}
}

// One somebody asked to stop is not handed over, and one the hand-over could
// not stop is not then counted as stopped by a person.
func TestAHandOverKeepsWhoAskedForTheStop(t *testing.T) {
	s, sess, tty := oneSession(t, func(f *fakePTY) { f.refused = syscall.EACCES })
	_, _ = s.HandOver(t.Context(), 40*time.Millisecond)
	tty.exit(3, nil)
	<-sess.Ended()
	if state, code, _ := sess.State(); state != StateExited || code != 3 {
		t.Errorf("state = %s %d, want its own exit", state, code)
	}

	s, sess, _ = oneSession(t, func(f *fakePTY) { f.refused = syscall.EACCES })
	_ = s.Kill(1)
	live, _ := s.HandOver(t.Context(), 40*time.Millisecond)
	if len(live) != 1 || sess.HandedOver() {
		t.Errorf("live = %v, handed over = %v: asked to stop, it must not come back", live, sess.HandedOver())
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

// A second stop while the program is still being spawned waits for it too: the
// first has marked the session killed, and the program may yet stay.
func TestASecondStopWhileSpawningIsNotAnsweredForAProgramThatStays(t *testing.T) {
	tty := newFakePTY()
	tty.refused = syscall.EACCES
	var s *Supervisor
	first, second := make(chan error, 1), make(chan error, 1)
	s = New(func(context.Context, pty.Spec) (pty.Session, error) {
		go func() { first <- s.Kill(1) }()
		sess, _ := s.Get(1)
		for state, _, _ := sess.State(); state != StateKilled; state, _, _ = sess.State() {
			time.Sleep(time.Millisecond)
		}
		go func() { second <- s.Kill(1) }()
		time.Sleep(20 * time.Millisecond)
		return tty, nil
	}, 4, 4)
	s.killGrace = 200 * time.Millisecond
	if _, err := s.Start(t.Context(), "", Request{ID: 1, Kind: KindClaudeCode, Dir: t.TempDir(),
		Params: Params{Workspace: "w", ServerName: "agentrq-w"}, MCPURL: "https://mcp.example.com/?token=t"}); err != nil {
		t.Fatal(err)
	}
	if a, b := <-first, <-second; !errors.Is(a, ErrStillRunning) || !errors.Is(b, ErrStillRunning) {
		t.Errorf("first = %v, second = %v, want both told it still runs", a, b)
	}
}
