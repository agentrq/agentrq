// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

// What a restart may meet: it begins only with every agent standing still, and
// then takes in no start and, once its note is closed, no stop.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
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

// slowRig is a restart rig whose second agent takes a while to go.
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

func noted(note restore.File) (ids []uint64) {
	for _, s := range note.Sessions {
		ids = append(ids, s.ID)
	}
	return ids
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
			var mu sync.Mutex
			var note restore.File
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
			if got := noted(note); !slices.Equal(got, []uint64{2}) {
				t.Errorf("the note names %v, want only the agent nobody stopped", got)
			}
			mu.Unlock()
			if fails {
				waitFor(t, func() bool { return len(h.link.Supervisor.Live()) == 1 }, "the other agent never came back")
				if _, err := os.Stat(restore.Path(rig.state)); err == nil {
					t.Error("the note of a called-off restart is still there")
				}
			}
			if slices.Contains(h.link.Supervisor.Running("work"), uint64(1)) {
				t.Error("the stopped agent is back")
			}
		})
	}
}

// Once the note is closed, a stop can no longer be kept, and is refused rather
// than confirmed.
func TestAStopAfterTheNoteIsClosedIsRefused(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	replacing, replace := make(chan struct{}), make(chan struct{})
	rig.atRestart = func() {
		close(replacing)
		<-replace
	}
	h := start(t, b, rig.option)
	launch(t, b, h, 1)

	done := make(chan error, 1)
	go func() { done <- h.link.Restarter.Now(context.Background()) }()
	<-replacing
	frame, err := wire.ControlFrame(wire.Control{ID: "stop-1", Op: wire.OpKillSession, Body: mustJSON(wire.KillSession{SessionID: 1})})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, frame)
	waitFor(t, func() bool { return len(b.controls(t, wire.OpStopResult)) == 1 }, "the stop was never answered")
	if got := string(b.controls(t, wire.OpStopResult)[0].Body); !strings.Contains(got, "is restarting") {
		t.Errorf("answered %s", got)
	}
	if killed(t, b, 1)() {
		t.Error("told it was killed")
	}
	close(replace)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A restart begins only with every agent standing still: one that is starting,
// or being started again, has it refused.
func TestARestartIsRefusedWhileAnAgentStarts(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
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

	if err := h.link.Restarter.Now(context.Background()); !errors.Is(err, supervisor.ErrStarting) {
		t.Errorf("Now = %v", err)
	}
	if rig.count() != 0 {
		t.Error("restarted")
	}
	// An update waits for it instead, for as long as its connection lasts.
	h.link.Restarter.Retry = time.Millisecond
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.link.Restarter.claim(gone, "update"); !errors.Is(err, supervisor.ErrStarting) {
		t.Errorf("claim = %v", err)
	}
	claimed := make(chan error, 1)
	go func() {
		done, err := h.link.Restarter.claim(context.Background(), "update")
		if err == nil {
			done()
		}
		claimed <- err
	}()
	time.Sleep(10 * time.Millisecond)
	close(spawn)
	if err := <-claimed; err != nil {
		t.Errorf("the update's claim = %v", err)
	}

	// Being started again is in motion too, between two agents as well.
	restored := h.link.Supervisor.Restoring()
	if err := h.link.Restarter.Now(context.Background()); !errors.Is(err, supervisor.ErrStarting) {
		t.Errorf("Now while restoring = %v", err)
	}
	restored()
}

// While one is under way there is no second restart and no new agent.
func TestNothingElseBeginsDuringARestart(t *testing.T) {
	b := newBackend(t)
	rig := newSlowRig(t)
	var mu sync.Mutex
	var note restore.File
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
	if err := other.Now(context.Background()); !errors.Is(err, supervisor.ErrRestarting) {
		t.Errorf("the second Now = %v", err)
	}
	b.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
		SessionID: 3, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
		MCPURL: "https://agentrq.example/mcp/ws?token=test", ServerName: "agentrq-workspace",
	}))
	waitFor(t, func() bool { return len(states(t, b, 3)) == 1 }, "the start was never answered")
	if st := states(t, b, 3)[0]; st.State != string(supervisor.StateFailed) || !strings.Contains(st.Error, "is restarting") {
		t.Errorf("the start was answered %+v", st)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := noted(note); !slices.Equal(got, []uint64{1, 2}) || rig.count() != 1 {
		t.Errorf("the note names %v after %d restarts", got, rig.count())
	}
}

// A stop that arrives before a restored agent is started keeps it stopped.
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
	blockNote(t, rig.state)
	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 1}))
	waitFor(t, killed(t, b, 1), "the stop was never answered")

	if err := <-done; !errors.Is(err, ErrNotRestarted) {
		t.Errorf("Now = %v, want the restart called off", err)
	}
	if rig.count() != 0 {
		t.Error("restarted on a note that names a stopped agent")
	}
}

// blockNote puts a folder in the note's place, which cannot be written over.
func blockNote(t *testing.T, state string) {
	t.Helper()
	if err := os.Remove(restore.Path(state)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(restore.Path(state)+"/in-the-way", 0o700); err != nil {
		t.Fatal(err)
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
		if err := h.link.Supervisor.Drop("work", 1); err != nil {
			return err
		}
		blockNote(t, rig.state)
		return nil
	}, func() error {
		undone = true
		return nil
	})

	if !errors.Is(err, ErrNotRestarted) || !undone || rig.count() != 0 {
		t.Errorf("handOver = %v, undone %v, restarts %d", err, undone, rig.count())
	}
}

// An agent still waiting for its connection is not carried over a restart.
func TestARestartLeavesOutThoseStillWaiting(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	var note restore.File
	rig.atRestart = func() { note = readNote(t, rig.state) }
	h := start(t, b, rig.option)
	launch(t, b, h, 1)
	h.link.Supervisor.Expect("home", 9)

	if got := h.link.Supervisor.Unstarted(); !slices.Equal(got, []uint64{9}) {
		t.Errorf("Unstarted = %v", got)
	}
	if err := h.link.Restarter.Now(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := noted(note); !slices.Equal(got, []uint64{1}) {
		t.Errorf("the note names %v", got)
	}
}

// A start refused by a restart under way is made once that one is given up,
// unless somebody stopped the agent meanwhile.
func TestARestoreRefusedByARestartComesBackAfterIt(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	h := start(t, b, rig.option)
	// The first launch answered, so the connection is up.
	launch(t, b, h, 1)
	h.link.Supervisor.Expect("work", 9, 10)
	done, err := h.link.Supervisor.BeginRestart()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{9, 10} {
		h.link.bringBack([]restore.Session{{ID: id, Profile: "work", Kind: "acp-gateway", Dir: h.link.Supervisor.Live()[0].Dir, Agent: "a", Model: "m", ServerName: "agentrq-workspace"}})
	}
	if got := h.link.Supervisor.Running("work"); !slices.Equal(got, []uint64{1, 9, 10}) {
		t.Errorf("Running = %v, want those on their way named", got)
	}
	if len(states(t, b, 9)) != 0 {
		t.Errorf("reported %+v of one still on its way", states(t, b, 9))
	}
	if err := h.link.Supervisor.Drop("work", 10); err != nil {
		t.Fatal(err)
	}
	done()
	waitFor(t, func() bool { return len(h.link.Supervisor.Live()) == 2 }, "the agent never came back")
	time.Sleep(50 * time.Millisecond)
	if got := h.link.Supervisor.Running("work"); !slices.Equal(got, []uint64{1, 9}) {
		t.Errorf("Running = %v", got)
	}
}

// Between a restart that failed and the agents it stopped being back, no other
// begins: they would be left out of its note.
func TestNoRestartBeginsUntilTheStoppedAreBack(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir(), err: errors.New("no exec")}
	h := start(t, b, rig.option)
	launch(t, b, h, 1)

	err := h.link.Restarter.Now(context.Background())
	if !errors.Is(err, ErrNotRestarted) {
		t.Fatalf("Now = %v", err)
	}
	if again := h.link.Restarter.Now(context.Background()); !errors.Is(again, supervisor.ErrStarting) {
		t.Errorf("a restart before they are back = %v", again)
	}
	h.link.recoverFrom(err)
	rig.err = nil
	if err := h.link.Restarter.Now(context.Background()); err != nil {
		t.Errorf("a restart once they are back = %v", err)
	}
}

// An update that waits for a starting agent outlives the connection that
// approved it, and ends with the daemon.
func TestAnUpdateWaitsAsLongAsTheDaemon(t *testing.T) {
	b := newBackend(t)
	h := start(t, b, (&restartRig{state: t.TempDir()}).option)
	life, end := context.WithCancel(context.Background())
	r := h.link.Restarter
	r.Life, r.Retry = life, time.Millisecond
	restored := h.link.Supervisor.Restoring()

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	claimed := make(chan error, 1)
	claim := func() {
		done, err := r.claim(gone, "update")
		if err == nil {
			done()
		}
		claimed <- err
	}
	go claim()
	time.Sleep(10 * time.Millisecond)
	restored()
	if err := <-claimed; err != nil {
		t.Errorf("claim = %v", err)
	}

	defer h.link.Supervisor.Restoring()()
	go claim()
	end()
	if err := <-claimed; !errors.Is(err, supervisor.ErrStarting) {
		t.Errorf("claim as the daemon ends = %v", err)
	}
}

// A stop that lands while a restored agent is starting is answered as stopped,
// and nothing afterwards says it failed.
func TestAStopWhileARestoreStartsStays(t *testing.T) {
	b := newBackend(t)
	spawning, spawn := make(chan struct{}), make(chan struct{})
	h := start(t, b, (&restartRig{state: t.TempDir()}).option, func(l *Link) {
		l.Supervisor = supervisor.New(func(context.Context, pty.Spec) (pty.Session, error) {
			close(spawning)
			<-spawn
			return newTTY(), nil
		}, 0, 0)
		l.Restarter.Supervisor = l.Supervisor
	})
	waitFor(t, func() bool { return len(b.controls(t, wire.OpHello)) == 1 }, "never connected")
	dir := t.TempDir()
	if _, _, err := supervisor.WriteMCPConfig(dir, supervisor.MCPEntry{Name: "agentrq-workspace", URL: "https://agentrq.example/mcp/ws"}); err != nil {
		t.Fatal(err)
	}
	h.link.Supervisor.Expect("work", 9)
	restored := make(chan struct{})
	go func() {
		defer close(restored)
		h.link.bringBack([]restore.Session{{ID: 9, Profile: "work", Kind: "acp-gateway", Dir: dir, Agent: "a", Model: "m", ServerName: "agentrq-workspace"}})
	}()
	<-spawning
	b.send(t, controlFrame(t, wire.OpKillSession, wire.KillSession{SessionID: 9}))
	waitFor(t, func() bool {
		sess, err := h.link.Supervisor.Get(9)
		if err != nil {
			return false
		}
		state, _, _ := sess.State()
		return state == supervisor.StateKilled
	}, "the stop never reached it")
	close(spawn)
	<-restored
	waitFor(t, killed(t, b, 9), "the stop was never answered")
	time.Sleep(50 * time.Millisecond)
	for _, st := range states(t, b, 9) {
		if st.State != string(supervisor.StateKilled) {
			t.Errorf("reported %q: %s", st.State, st.Error)
		}
	}
}
