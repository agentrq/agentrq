// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package supervisor

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/wire"
)

func gatewayRequest(t *testing.T, id uint64) Request {
	t.Helper()
	return Request{
		ID: id, Kind: KindACPGateway, Dir: t.TempDir(), MCPURL: testURL,
		Params: Params{Model: "m", Agent: "a", ServerName: "agentrq-workspace"},
	}
}

// A handed-over session is stopped, and still named until it is started again:
// the backend deletes the row of anything a heartbeat leaves out.
func TestHandOverStopsTheSessionsAndKeepsNamingThem(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	for _, id := range []uint64{4, 2} {
		if _, err := s.Start(t.Context(), "work", gatewayRequest(t, id)); err != nil {
			t.Fatal(err)
		}
	}

	handed, _ := s.HandOver(t.Context(), 5*time.Second)
	if len(handed) != 2 || !handed[0].HandedOver() || !handed[1].HandedOver() {
		t.Fatalf("handed over %v", handed)
	}
	if live := s.Live(); len(live) != 0 {
		t.Errorf("%d sessions are still running", len(live))
	}
	if got := s.Running("work"); !slices.Equal(got, []uint64{2, 4}) {
		t.Errorf("Running() = %v, want both sessions still named", got)
	}

	// Started again under the same id, which the stopped session must not
	// block, and named once.
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 4)); err != nil {
		t.Fatalf("starting a handed-over session again: %v", err)
	}
	if got := s.Running("work"); !slices.Equal(got, []uint64{2, 4}) {
		t.Errorf("Running() = %v after one came back", got)
	}

	s.Abandon()
	if got := s.Running("work"); !slices.Equal(got, []uint64{4}) {
		t.Errorf("Running() = %v after abandoning the rest, want only the one running", got)
	}
}

// Its end is not reported: that report deletes the row the restored agent
// needs to be listed and stopped.
func TestAHandedOverSessionsEndIsNotReported(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	rep := &recordingReporter{}
	c := control(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: string(KindACPGateway), Dir: t.TempDir(),
		Model: "m", Agent: "a", MCPURL: testURL, ServerName: "agentrq-workspace",
	})
	if err := s.Handle(t.Context(), "work", c, rep); err != nil {
		t.Fatal(err)
	}
	rep.waitFor(t, string(StateRunning))

	s.HandOver(t.Context(), 5*time.Second)
	time.Sleep(50 * time.Millisecond) // time for a report that must not come
	for _, st := range rep.all() {
		if st.State != string(StateRunning) {
			t.Errorf("reported %q for a session that is coming back", st.State)
		}
	}
}

// A login is not coming back: it stops with the rest, its end is reported,
// so the dialog waiting on it hears, and it is not named afterwards, while
// the agent beside it is handed over as before.
func TestAHandOverReportsTheEndOfALogin(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	rep := &recordingReporter{}
	login := control(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: string(KindACPLogin), Agent: "antigravity-acp", AuthMethod: "terminal-login", Dir: t.TempDir(),
	})
	if err := s.Handle(t.Context(), "work", login, rep); err != nil {
		t.Fatal(err)
	}
	rep.waitFor(t, string(StateRunning))
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 8)); err != nil {
		t.Fatal(err)
	}

	handed, _ := s.HandOver(t.Context(), 5*time.Second)
	if len(handed) != 2 {
		t.Fatalf("stopped %d sessions, want both", len(handed))
	}
	for _, sess := range handed {
		if want := sess.Kind != KindACPLogin; sess.HandedOver() != want {
			t.Errorf("%s: HandedOver() = %v, want %v", sess.Kind, sess.HandedOver(), want)
		}
	}
	if got := rep.waitFor(t, string(StateKilled)); got.SessionID != 7 || got.Kind != string(KindACPLogin) {
		t.Errorf("reported %+v, want the login's end", got)
	}
	if got := s.Running("work"); !slices.Equal(got, []uint64{8}) {
		t.Errorf("Running() = %v, want only the agent coming back", got)
	}
}

// A process that ignores the hang-up must not hold the restart open, and
// stays listed as the live process it still is.
func TestHandOverGivesUpOnAProcessThatWillNotGo(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 9)); err != nil {
		t.Fatal(err)
	}
	_, p := st.last()
	p.blockWait(t)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	s.HandOver(ctx, time.Minute)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("HandOver waited %v", elapsed)
	}
	if got := s.Running("work"); !slices.Equal(got, []uint64{9}) {
		t.Errorf("Running() = %v, want the session once", got)
	}
	if _, err := s.Get(9); err != nil {
		t.Errorf("a session that has not ended was dropped: %v", err)
	}
}

func TestHandOverWaitsNoLongerThanItsGrace(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 9)); err != nil {
		t.Fatal(err)
	}
	_, p := st.last()
	p.blockWait(t)

	start := time.Now()
	s.HandOver(t.Context(), 50*time.Millisecond)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("HandOver waited %v", elapsed)
	}
}

// A session expected back that is running already is named once.
func TestAnExpectedSessionAlreadyRunningIsNamedOnce(t *testing.T) {
	s := New((&recordingStarter{}).start, 0, 0)
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 5)); err != nil {
		t.Fatal(err)
	}
	s.Expect("work", 5, 6)
	if got := s.Running("work"); !slices.Equal(got, []uint64{5, 6}) {
		t.Errorf("Running() = %v", got)
	}
}

// An agent whose program is not being started yet has nothing to be started
// again from: it is stopped, as one a person stopped is.
func TestHandOverDoesNotCountOnAForkStillBeingMade(t *testing.T) {
	st := &recordingStarter{}
	s := New(st.start, 0, 0)
	s.Home = t.TempDir()
	preparing := make(chan struct{})
	s.PrepareDir = func(ctx context.Context, _, _, _ string, _ Progress) (string, error) {
		close(preparing)
		<-ctx.Done()
		return "", ctx.Err()
	}
	req := gatewayRequest(t, 3)
	req.Fork = &wire.ForkSpec{From: t.TempDir(), ID: forkID}
	started := make(chan error, 1)
	go func() {
		_, err := s.Start(t.Context(), "work", req)
		started <- err
	}()
	<-preparing

	live, stuck := s.HandOver(t.Context(), time.Second)
	if len(live) != 1 || live[0].HandedOver() || len(stuck) != 0 {
		t.Errorf("handed over %v, stuck %v", live, stuck)
	}
	if err := <-started; !errors.Is(err, ErrStoppedWhileStarting) {
		t.Errorf("Start = %v", err)
	}
	if got := s.Running("work"); len(got) != 0 {
		t.Errorf("Running() = %v, want none", got)
	}
}

// handedOverAtSpawn starts a session whose program appears only once a
// hand-over, of the given wait, has begun and the test lets it.
func handedOverAtSpawn(t *testing.T, wait time.Duration, spawned func() (pty.Session, error), made ...**Supervisor) (*Supervisor, *Session, chan []*Session, error) {
	t.Helper()
	handed := make(chan []*Session, 1)
	var s *Supervisor
	s = New(func(context.Context, pty.Spec) (pty.Session, error) {
		go func() {
			live, _ := s.HandOver(context.Background(), wait)
			handed <- live
		}()
		sess, err := s.Get(1)
		if err != nil {
			t.Error(err)
		}
		for state, _, _ := sess.State(); state != StateKilled; state, _, _ = sess.State() {
			time.Sleep(time.Millisecond)
		}
		if wait < 100*time.Millisecond {
			live := <-handed
			handed <- live
		}
		return spawned()
	}, 0, 0)
	for _, m := range made {
		*m = s
	}
	sess, err := s.Start(t.Context(), "work", gatewayRequest(t, 1))
	return s, sess, handed, err
}

// A start that fails while a restart waits for it is nothing to start again.
func TestHandOverForgetsAStartThatFailed(t *testing.T) {
	no := errors.New("no such program")
	s, _, handed, err := handedOverAtSpawn(t, 5*time.Second, func() (pty.Session, error) { return nil, no })
	if !errors.Is(err, no) {
		t.Fatalf("Start = %v", err)
	}
	if live := <-handed; len(live) != 1 || live[0].HandedOver() {
		t.Errorf("handed over %v", live)
	}
	if got := s.Running("work"); len(got) != 0 {
		t.Errorf("Running() = %v, want none", got)
	}
}

// A restart that gave up on a slow start leaves the agent running.
func TestAnAgentTooSlowToStartForAHandOverStays(t *testing.T) {
	var listed []uint64
	var hung *Supervisor
	s, sess, handed, err := handedOverAtSpawn(t, 40*time.Millisecond, func() (pty.Session, error) {
		listed = hung.Running("work") // given up on, and still not there
		return newFakePTY(), nil
	}, &hung)
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	<-handed
	if !slices.Equal(listed, []uint64{1}) {
		t.Errorf("Running() = %v while it was still starting", listed)
	}
	if state, _, _ := sess.State(); state != StateRunning || sess.HandedOver() {
		t.Errorf("state = %s, handed over %v", state, sess.HandedOver())
	}
	if got := s.Running("work"); !slices.Equal(got, []uint64{1}) {
		t.Errorf("Running() = %v", got)
	}
}

// Only the profile whose session it is takes it out of those coming back.
func TestOnlyItsOwnProfileDropsASession(t *testing.T) {
	s := New((&recordingStarter{}).start, 0, 0)
	s.Expect("work", 8)
	s.Drop("home", 8)
	if s.Dropped(8) || !slices.Equal(s.Running("work"), []uint64{8}) {
		t.Errorf("dropped by another profile: Running() = %v", s.Running("work"))
	}
	s.Drop("work", 8)
	if !s.Dropped(8) || len(s.Running("work")) != 0 {
		t.Errorf("Running() = %v after the stop", s.Running("work"))
	}
	req := gatewayRequest(t, 8)
	req.Restored = true
	if _, err := s.Start(t.Context(), "work", req); !errors.Is(err, ErrStoppedWhileStarting) {
		t.Errorf("Start = %v, want the stopped one refused", err)
	}
}

// A restart under way refuses a new agent, and holds one coming back until it
// is given up.
func TestNothingStartsWhileARestartIsUnderWay(t *testing.T) {
	s := New((&recordingStarter{}).start, 0, 0)
	done, ok := s.BeginRestart()
	if !ok {
		t.Fatal("no restart to claim")
	}
	if _, ok := s.BeginRestart(); ok {
		t.Error("claimed twice")
	}
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 1)); !errors.Is(err, ErrRestarting) {
		t.Errorf("Start = %v", err)
	}
	req := gatewayRequest(t, 2)
	req.Restored = true
	started := make(chan error, 1)
	go func() {
		_, err := s.Start(t.Context(), "work", req)
		started <- err
	}()
	select {
	case err := <-started:
		t.Fatalf("started during the restart: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	done()
	if err := <-started; err != nil {
		t.Errorf("Start after it was given up = %v", err)
	}
}

// restoring starts a restored session whose program is held until spawn closes.
func restoring(t *testing.T, spawn chan struct{}) (*Supervisor, chan error) {
	t.Helper()
	spawning := make(chan struct{})
	s := New(func(context.Context, pty.Spec) (pty.Session, error) {
		close(spawning)
		<-spawn
		return newFakePTY(), nil
	}, 0, 0)
	req := gatewayRequest(t, 1)
	req.Restored = true
	started := make(chan error, 1)
	go func() {
		_, err := s.Start(context.Background(), "work", req)
		started <- err
	}()
	<-spawning
	return s, started
}

// A restart that meets an agent coming back waits for it, and takes it along.
func TestAHandOverTakesAlongAnAgentComingBack(t *testing.T) {
	spawn := make(chan struct{})
	s, started := restoring(t, spawn)
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(spawn)
	}()
	live, stuck := s.HandOver(t.Context(), 5*time.Second)
	if len(live) != 1 || !live[0].HandedOver() || len(stuck) != 0 {
		t.Errorf("handed over %v, stuck %v", live, stuck)
	}
	if err := <-started; err != nil {
		t.Errorf("Start = %v", err)
	}
}

// Stopped while it is coming back, it was stopped on purpose.
func TestAStopOfAnAgentComingBackIsRecorded(t *testing.T) {
	spawn := make(chan struct{})
	s, started := restoring(t, spawn)
	s.Drop("work", 1)
	if !s.Dropped(1) {
		t.Error("not recorded")
	}
	killed := make(chan error, 1)
	go func() { killed <- s.Kill(1) }()
	sess, err := s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	for state, _, _ := sess.State(); state != StateKilled; state, _, _ = sess.State() {
		time.Sleep(time.Millisecond)
	}
	close(spawn)
	if err := <-started; !errors.Is(err, ErrStoppedWhileStarting) {
		t.Errorf("Start = %v", err)
	}
	if err := <-killed; err != nil {
		t.Errorf("Kill = %v", err)
	}
}

// A stop is seen by a hand-over that has yet to look, before it ends anything.
func TestADroppedAgentIsNotHandedOver(t *testing.T) {
	s := New((&recordingStarter{}).start, 0, 0)
	if _, err := s.Start(t.Context(), "work", gatewayRequest(t, 1)); err != nil {
		t.Fatal(err)
	}
	s.Drop("work", 1)
	live, _ := s.HandOver(t.Context(), 5*time.Second)
	if len(live) != 1 || live[0].HandedOver() {
		t.Errorf("handed over %v", live)
	}
	if got := s.Running("work"); len(got) != 0 {
		t.Errorf("Running() = %v", got)
	}
}

// However many coming back hang, a hand-over waits no longer than its grace.
func TestAHandOverGivesUpOnAgentsThatNeverComeBack(t *testing.T) {
	spawn := make(chan struct{})
	spawning := make(chan struct{}, 2)
	s := New(func(context.Context, pty.Spec) (pty.Session, error) {
		spawning <- struct{}{}
		<-spawn
		return newFakePTY(), nil
	}, 0, 0)
	started := make(chan struct{}, 2)
	for _, id := range []uint64{1, 2} {
		req := gatewayRequest(t, id)
		req.Restored = true
		go func() {
			_, _ = s.Start(context.Background(), "work", req)
			started <- struct{}{}
		}()
		<-spawning
	}
	done := make(chan struct{})
	go func() {
		s.HandOver(context.Background(), 40*time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
	close(spawn)
	<-started
	<-started
}

// A stop that lands while a restart is called off is not named to come back.
func TestAStoppedSessionIsNotAwaited(t *testing.T) {
	s := New((&recordingStarter{}).start, 0, 0)
	s.Expect("work", 8)
	s.Drop("work", 8)
	s.Await(restore.Session{ID: 8, Profile: "work"})
	if got := s.Running("work"); len(got) != 0 || len(s.Waiting()) != 0 {
		t.Errorf("Running() = %v, Waiting() = %v", got, s.Waiting())
	}
}
