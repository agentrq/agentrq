// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

// What a restart may meet while it waits for the agents to go.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// deafTTY ignores a hang-up, so a restart waits for it; asked closes on the first.
type deafTTY struct {
	*fakeTTY
	once  sync.Once
	asked chan struct{}
}

func (d *deafTTY) Terminate(force bool) error {
	if !force {
		d.once.Do(func() { close(d.asked) })
		return nil
	}
	return d.fakeTTY.Terminate(true)
}

// slowRig is a restart rig whose session 2 takes a while to go.
type slowRig struct {
	restartRig
	asked chan struct{}
}

func newSlowRig(t *testing.T) *slowRig {
	return &slowRig{restartRig: restartRig{state: t.TempDir()}, asked: make(chan struct{})}
}

func (r *slowRig) option(l *Link) {
	r.restartRig.option(l)
	var mu sync.Mutex
	started := 0
	l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) {
		mu.Lock()
		defer mu.Unlock()
		if started++; started == 2 {
			return &deafTTY{fakeTTY: newTTY(), asked: r.asked}, nil
		}
		return newTTY(), nil
	}, 0, 0)
	l.Restarter.Supervisor = l.Supervisor
}

func killed(t *testing.T, b *fakeBackend, id uint64) func() bool {
	return func() bool {
		return slices.ContainsFunc(states(t, b, id), func(st wire.SessionState) bool { return st.State == string(supervisor.StateKilled) })
	}
}

// An agent somebody stops while a restart waits for another is not started
// again, whether the restart then happens or not.
func TestAStopDuringARestartIsNotUndone(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(map[bool]string{false: "restarted", true: "called off"}[fails], func(t *testing.T) {
			b := newBackend(t)
			rig := newSlowRig(t)
			if fails {
				rig.err = errors.New("no exec")
			}
			var note restore.File
			var mu sync.Mutex
			rig.atRestart = func() {
				mu.Lock()
				defer mu.Unlock()
				note = readNote(t, rig.state)
			}
			h := start(t, b, rig.option)
			launch(t, b, h, 1)
			launch(t, b, h, 2)

			b.send(t, controlFrame(t, wire.OpRestart, struct{}{}))
			<-rig.asked
			b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 1}))
			waitFor(t, killed(t, b, 1), "the stop was never answered")
			waitFor(t, func() bool { return rig.count() == 1 }, "the daemon never tried to restart")

			mu.Lock()
			for _, s := range note.Sessions {
				if s.ID == 1 {
					t.Error("the note starts the stopped agent again")
				}
			}
			mu.Unlock()
			if fails {
				waitFor(t, func() bool { return len(h.link.Supervisor.Live()) == 1 }, "the other agent never came back")
				time.Sleep(50 * time.Millisecond)
			}
			if slices.Contains(h.link.Supervisor.Running("work"), uint64(1)) {
				t.Error("the stopped agent is back")
			}
		})
	}
}

// A stop that arrives before a restored session is started keeps it stopped.
func TestAStopBeforeARestoreKeepsItStopped(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	h := start(t, b, rig.option)
	h.link.Supervisor.Expect("work", 9)

	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 9}))
	waitFor(t, killed(t, b, 9), "the stop was never answered")
	h.link.Restore(context.Background(), h.link.live.conn, restore.Session{ID: 9, Profile: "work", Kind: "acp-gateway", Dir: t.TempDir(), Agent: "a", Model: "m", ServerName: "agentrq-workspace"})

	if got := h.link.Supervisor.Running("work"); len(got) != 0 {
		t.Errorf("Running = %v, want none", got)
	}
	time.Sleep(50 * time.Millisecond)
	for _, st := range states(t, b, 9) {
		if st.State != string(supervisor.StateKilled) {
			t.Errorf("reported %q after the stop", st.State)
		}
	}
}

// A second restart while one is under way is refused: it would write its own
// note over the first one's, without the agents that one is stopping.
func TestASecondRestartIsRefusedWhileOneIsUnderWay(t *testing.T) {
	b := newBackend(t)
	rig := newSlowRig(t)
	var note restore.File
	var mu sync.Mutex
	rig.atRestart = func() {
		mu.Lock()
		defer mu.Unlock()
		note = readNote(t, rig.state)
	}
	h := start(t, b, rig.option)
	launch(t, b, h, 1)
	launch(t, b, h, 2)

	first := make(chan error, 1)
	go func() { first <- h.link.Restarter.Now(context.Background()) }()
	<-rig.asked
	// Another profile's link has a restarter of its own.
	other := *h.link.Restarter
	if err := other.Now(context.Background()); !errors.Is(err, ErrRestarting) {
		t.Errorf("the second Now = %v", err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(note.Sessions) != 2 || rig.count() != 1 {
		t.Errorf("note = %+v after %d restarts, want both agents and one", note.Sessions, rig.count())
	}
}

// A note that cannot be rewritten still names an agent that must not come back,
// so the daemon does not restart on it.
func TestARestartIsCalledOffWhenTheNoteCannotBeRewritten(t *testing.T) {
	b := newBackend(t)
	rig := newSlowRig(t)
	h := start(t, b, rig.option)
	launch(t, b, h, 1)
	launch(t, b, h, 2)

	done := make(chan error, 1)
	go func() { done <- h.link.Restarter.Now(context.Background()) }()
	<-rig.asked
	// A folder in the note's place cannot be written over.
	if err := os.Remove(restore.Path(rig.state)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restore.Path(rig.state)+"/in-the-way", 0o700); err != nil {
		t.Fatal(err)
	}
	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 1}))
	waitFor(t, killed(t, b, 1), "the stop was never answered")

	if err := <-done; !errors.Is(err, ErrNotRestarted) {
		t.Errorf("Now = %v, want the restart called off", err)
	}
	if rig.count() != 0 {
		t.Error("restarted on a note that names a stopped agent")
	}
}

// A restart while an agent is being started keeps its row: it either comes back
// or was never running.
func TestARestartWhileAnAgentStartsKeepsItsRow(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	var note restore.File
	var mu sync.Mutex
	rig.atRestart = func() {
		mu.Lock()
		defer mu.Unlock()
		note = readNote(t, rig.state)
	}
	spawning, spawn := make(chan struct{}), make(chan struct{})
	h := start(t, b, rig.option, func(l *Link) {
		l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) {
			close(spawning)
			<-spawn
			return newTTY(), nil
		}, 0, 0)
		l.Restarter.Supervisor = l.Supervisor
	})
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 7, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	<-spawning

	// Asked by another profile's link: this one is busy with the start.
	done := make(chan error, 1)
	go func() { done <- h.link.Restarter.Now(context.Background()) }()
	waitFor(t, func() bool {
		sess, err := h.link.Supervisor.Get(7)
		if err != nil {
			return false
		}
		state, _, _ := sess.State()
		return state == supervisor.StateKilled
	}, "the restart never reached the agent")
	close(spawn)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(note.Sessions) != 1 || note.Sessions[0].ID != 7 {
		t.Errorf("note = %+v, want the agent", note.Sessions)
	}
	for _, st := range states(t, b, 7) {
		if st.State != string(supervisor.StateRunning) {
			t.Errorf("reported %q for an agent that is coming back", st.State)
		}
	}
}

func readNote(t *testing.T, dir string) (note restore.File) {
	t.Helper()
	raw, err := os.ReadFile(restore.Path(dir))
	if err == nil {
		err = json.Unmarshal(raw, &note)
	}
	if err != nil {
		t.Errorf("no note at the handover: %v", err)
	}
	return note
}

// A restart that did not happen gives up its claim, so the next one is made.
func TestACalledOffRestartMayBeAskedAgain(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir(), err: errors.New("no exec")}
	h := start(t, b, rig.option)
	for range 2 {
		if err := h.link.Restarter.Now(context.Background()); errors.Is(err, ErrRestarting) || !errors.Is(err, ErrNotRestarted) {
			t.Fatalf("Now = %v", err)
		}
	}
}

// A stop that lands while the new release is put in place calls the update off
// when the note cannot say so, and puts the old release back.
func TestAnUpdateIsUndoneWhenALateStopCannotBeSaved(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	h := start(t, b, rig.option)
	launch(t, b, h, 1)

	undone := false
	err := h.link.Restarter.handOver(context.Background(), "update", "next", func() error {
		h.link.Supervisor.Drop("work", 1)
		if err := os.Remove(restore.Path(rig.state)); err != nil {
			return err
		}
		return os.MkdirAll(restore.Path(rig.state)+"/in-the-way", 0o700)
	}, func() error {
		undone = true
		return nil
	})

	if !errors.Is(err, ErrNotRestarted) || !undone || rig.count() != 0 {
		t.Errorf("handOver = %v, undone %v, restarts %d", err, undone, rig.count())
	}
}

// A second restart, made before the agents of a called-off one are back, keeps
// them in its note.
func TestARestartKeepsThoseStillWaiting(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	var note restore.File
	rig.atRestart = func() { note = readNote(t, rig.state) }
	h := start(t, b, rig.option)
	launch(t, b, h, 1)
	h.link.Supervisor.Await(restore.Session{ID: 9, Profile: "home", Kind: "acp-gateway", Dir: t.TempDir()})

	if err := h.link.Restarter.Now(context.Background()); err != nil {
		t.Fatal(err)
	}
	var ids []uint64
	for _, s := range note.Sessions {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []uint64{1, 9}) {
		t.Errorf("the note names %v, want both", ids)
	}
}

// What a called-off restart gives back to be started is what it stopped, not
// what was waiting already, which whoever owes it starts.
func TestACalledOffRestartGivesBackOnlyWhatItStopped(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir(), err: errors.New("no exec")}
	h := start(t, b, rig.option)
	launch(t, b, h, 1)
	h.link.Supervisor.Await(restore.Session{ID: 9, Profile: "home"})

	err := h.link.Restarter.Now(context.Background())
	var off *calledOff
	if !errors.As(err, &off) || len(off.sessions) != 1 || off.sessions[0].ID != 1 {
		t.Fatalf("Now = %v", err)
	}
	waiting := h.link.Supervisor.Waiting()
	if len(waiting) != 2 || waiting[0].ID != 1 || waiting[1].ID != 9 {
		t.Errorf("waiting %+v, want both named until they are started", waiting)
	}
}

// The note of a restart under way is not removed by the one called off before it.
func TestRecoveryLeavesTheNoteOfARestartUnderWay(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	h := start(t, b, rig.option)
	if err := restore.Write(rig.state, restore.File{Reason: "restart"}); err != nil {
		t.Fatal(err)
	}
	done, ok := h.link.Supervisor.BeginRestart()
	if !ok {
		t.Fatal("no restart to claim")
	}
	h.link.recoverFrom(&calledOff{})
	if _, err := os.Stat(restore.Path(rig.state)); err != nil {
		t.Errorf("the note is gone: %v", err)
	}
	done()
	h.link.recoverFrom(&calledOff{})
	if _, err := os.Stat(restore.Path(rig.state)); err == nil {
		t.Error("the note is still there")
	}
}
