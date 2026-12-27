// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// An agent that cannot be stopped is not started a second time: the restart is
// off, the note keeps only those that did stop, and it stays running.
func TestARestartIsCalledOffWhenAnAgentWillNotStop(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	var ttys []*fakeTTY
	h := start(t, b, rig.option, func(l *Link) {
		l.Supervisor = supervisor.New(func(_ context.Context, spec pty.Spec) (pty.Session, error) {
			if _, err := os.Stat(spec.Dir); err != nil {
				return nil, err
			}
			rig.mu.Lock()
			defer rig.mu.Unlock()
			ttys = append(ttys, newTTY())
			return ttys[len(ttys)-1], nil
		}, 0, 0)
		l.Restarter.Supervisor = l.Supervisor
	})
	launch(t, b, h, 1)
	launch(t, b, h, 2)
	rig.mu.Lock()
	stuck := ttys[1]
	rig.mu.Unlock()
	stuck.mu.Lock()
	stuck.refused = errors.New("kill: permission denied")
	stuck.mu.Unlock()
	t.Cleanup(func() { _ = stuck.Close() })

	err := h.link.Restarter.Now(context.Background())
	if !errors.Is(err, ErrNotRestarted) || !strings.Contains(err.Error(), "could not be stopped: the agent is still running: kill: permission denied") {
		t.Fatalf("Now = %v", err)
	}
	if rig.count() != 0 {
		t.Error("restarted past an agent that is still there")
	}
	var off *calledOff
	if !errors.As(err, &off) || len(off.sessions) != 1 || off.sessions[0].ID != 1 {
		t.Errorf("to bring back = %+v; want only the one that stopped", off)
	}
	if _, err := os.Stat(restore.Path(rig.state)); !os.IsNotExist(err) {
		t.Errorf("the note of a called-off restart is still there: %v", err)
	}
	// The one that stopped is named until it is brought back, the other is
	// running.
	if got := h.link.Supervisor.Running("work"); !slices.Equal(got, []uint64{1, 2}) {
		t.Errorf("Running = %v", got)
	}
	h.link.Supervisor.Abandon()
	if got := h.link.Supervisor.Running("work"); !slices.Equal(got, []uint64{2}) {
		t.Errorf("Running = %v, want the one still there", got)
	}
}

// Two accounts on one machine: one's stuck agent calls off the other's
// restart, and each gets its own agents back. Neither server is told the
// other's folders.
func TestACalledOffRestartBringsEveryProfilesAgentsBack(t *testing.T) {
	work, home := newBackend(t), newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	var mu sync.Mutex
	ttys := map[string]*fakeTTY{}
	sup := supervisor.New(func(_ context.Context, spec pty.Spec) (pty.Session, error) {
		mu.Lock()
		defer mu.Unlock()
		tty := newTTY()
		ttys[spec.Dir] = tty
		return tty, nil
	}, 0, 0)
	rig.option(&Link{})
	siblings := &Siblings{}
	join := func(l *Link) {
		r := &Restarter{}
		rig.option(l)
		*r = *l.Restarter
		r.Supervisor, l.Supervisor, l.Restarter = sup, sup, r
		siblings.Join(l)
	}
	h := start(t, work, join)
	other := start(t, home, join, func(l *Link) { l.Profile = "home" })

	launch(t, work, h, 1)
	for _, id := range []uint64{2, 3} {
		home.send(t, controlFrame(t, wire.OpStartSession, wire.StartSession{
			SessionID: id, Kind: "acp-gateway", Dir: t.TempDir(), Model: "m", Agent: "a",
			MCPURL: "https://agentrq.example/mcp/ws?token=home", ServerName: "agentrq-workspace",
		}))
		waitFor(t, running(other.link.Supervisor, id), "the session never started")
	}
	stuckSession, err := sup.Get(3)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	stuck := ttys[stuckSession.Dir]
	mu.Unlock()
	stuck.mu.Lock()
	stuck.refused = errors.New("kill: permission denied")
	stuck.mu.Unlock()
	t.Cleanup(func() { _ = stuck.Close() })

	work.send(t, controlFrame(t, wire.OpRestart, struct{}{}))

	back := func(b *fakeBackend, id uint64) func() bool {
		return func() bool {
			for _, st := range states(t, b, id) {
				if st.Restored && st.State == string(supervisor.StateRunning) {
					return true
				}
			}
			return false
		}
	}
	waitFor(t, back(work, 1), "the asking account's agent never came back")
	waitFor(t, back(home, 2), "the other account's agent never came back")
	waitFor(t, func() bool { return slices.Equal(sup.Running("home"), []uint64{2, 3}) }, "home does not run its two agents")

	said := func(b *fakeBackend) (out string) {
		for _, c := range b.controls(t, wire.OpError) {
			out += string(c.Body)
		}
		return out
	}
	waitFor(t, func() bool { return said(work) != "" }, "the failure was never reported")
	if got := said(work); strings.Contains(got, stuckSession.Dir) || !strings.Contains(got, "another account on this machine") {
		t.Errorf("the asking server was told %s", got)
	}
}

// A profile between connections when a restart is called off gets its agents
// back on its next one.
func TestAProfileThatIsAwayGetsItsAgentsBackWhenItConnects(t *testing.T) {
	b := newBackend(t)
	rig := &restartRig{state: t.TempDir()}
	away := New("home", "", Identity{}, nil, nil, quietLog())
	rig.option(away)
	away.bringBack([]restore.Session{{ID: 4, Profile: "home"}})
	if got := away.takeOwed(); len(got) != 1 || got[0].ID != 4 {
		t.Fatalf("owed %+v", got)
	}

	h := start(t, b, rig.option, func(l *Link) {
		l.owed = []restore.Session{{ID: 5, Profile: "work", Kind: "acp-gateway", Dir: t.TempDir(), Agent: "a", Model: "m", ServerName: "agentrq-workspace"}}
	})
	waitFor(t, func() bool { return len(states(t, b, 5)) > 0 }, "the owed session was never started")
	if got := h.link.takeOwed(); len(got) != 0 {
		t.Errorf("still owed %+v", got)
	}
}
