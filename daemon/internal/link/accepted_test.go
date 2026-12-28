// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package link

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
	"github.com/agentrq/agentrq/daemon/wire"
)

// A server that says when it takes the machine is waited for: a saved agent is
// named as on its way and started only then.
func TestSavedAgentsWaitToBeAccepted(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	dir := t.TempDir()
	if _, _, err := supervisor.WriteMCPConfig(dir, supervisor.MCPEntry{Name: "agentrq-workspace", URL: "https://agentrq.example/mcp/ws?token=test"}); err != nil {
		t.Fatal(err)
	}
	saved := func(id uint64) restore.Session {
		return restore.Session{ID: id, Profile: "work", Kind: string(supervisor.KindACPGateway), Dir: dir, ServerName: "agentrq-workspace", Model: "m", Agent: "a"}
	}
	h := start(t, b, func(l *Link) {
		l.Supervisor.Expect("work", 9, 10)
		l.Pending = []restore.Session{saved(9)}
	})
	if !slices.Contains(h.link.capabilities(), wire.CapabilityAwaitsAccept) {
		t.Fatal("it does not say it waits")
	}
	// One stopped for a restart that was called off waits too.
	h.link.bringBack([]restore.Session{saved(10)})
	time.Sleep(50 * time.Millisecond)
	if n := len(h.link.Supervisor.Live()); n != 0 {
		t.Fatalf("%d started before it was accepted", n)
	}
	if got := h.link.Supervisor.Running("work"); !slices.Equal(got, []uint64{9, 10}) {
		t.Errorf("named %v", got)
	}

	accept, err := wire.ControlFrame(wire.Control{Op: wire.OpAccepted})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, accept)
	waitFor(t, func() bool { return len(h.link.Supervisor.Live()) == 2 }, "not started once accepted")
	b.send(t, accept)
	time.Sleep(50 * time.Millisecond)
	if n := len(h.link.Supervisor.Live()); n != 2 {
		t.Errorf("%d after being told twice", n)
	}
}

// A restart while the machine waits keeps the saved agents in its note; one
// called off leaves them waiting once, not twice.
func TestARestartKeepsTheAgentsStillWaiting(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	rig := &restartRig{state: t.TempDir()}
	var noted []uint64
	rig.atRestart = func() {
		note, err := restore.Take(rig.state, time.Now())
		if err != nil {
			t.Error(err)
		}
		noted = nil
		for _, s := range note.Sessions {
			noted = append(noted, s.ID)
		}
	}
	rig.err = errors.New("no exec")
	saved := restore.Session{ID: 9, Profile: "work", Kind: string(supervisor.KindACPGateway), Dir: t.TempDir(), ServerName: "agentrq-workspace", Model: "m", Agent: "a"}
	siblings := &Siblings{}
	h := start(t, b, rig.option, func(l *Link) {
		siblings.Join(l)
		l.Restarter.Waiting = siblings.Waiting
		l.Supervisor.Expect("work", 9, 10)
		dropped := saved
		dropped.ID = 10
		l.Pending = []restore.Session{saved, dropped}
	})
	if err := h.link.Supervisor.Drop("work", 10); err != nil {
		t.Fatal(err)
	}
	err := h.link.Restarter.Now(context.Background())
	if !errors.Is(err, ErrNotRestarted) {
		t.Fatalf("Now = %v", err)
	}
	if !slices.Equal(noted, []uint64{9}) {
		t.Errorf("the note named %v", noted)
	}
	h.link.recoverFrom(err)
	if got := siblings.Waiting(); len(h.link.Supervisor.Live()) != 0 || len(got) != 2 {
		t.Errorf("%d started, waiting %+v", len(h.link.Supervisor.Live()), got)
	}
}

// Accepted while a restart is being made, the saved agents stay where its note
// is made of them, and start should it be called off.
func TestAcceptedDuringARestartStartsNothingUntilItIsCalledOff(t *testing.T) {
	b := newBackend(t)
	b.answer = http.Header{wire.AcceptsHeader: {"1"}}
	dir := t.TempDir()
	if _, _, err := supervisor.WriteMCPConfig(dir, supervisor.MCPEntry{Name: "agentrq-workspace", URL: "https://agentrq.example/mcp/ws?token=test"}); err != nil {
		t.Fatal(err)
	}
	saved := restore.Session{ID: 9, Profile: "work", Kind: string(supervisor.KindACPGateway), Dir: dir, ServerName: "agentrq-workspace", Model: "m", Agent: "a"}
	siblings := &Siblings{}
	h := start(t, b, func(l *Link) {
		siblings.Join(l)
		l.Supervisor.Expect("work", 9)
		l.Pending = []restore.Session{saved}
	})
	calledOff, err := h.link.Supervisor.BeginRestart()
	if err != nil {
		t.Fatal(err)
	}
	accept, err := wire.ControlFrame(wire.Control{Op: wire.OpAccepted})
	if err != nil {
		t.Fatal(err)
	}
	b.send(t, accept)
	time.Sleep(50 * time.Millisecond)
	if got := siblings.Waiting(); len(got) != 1 || len(h.link.Supervisor.Live()) != 0 {
		t.Fatalf("waiting %+v, %d started", got, len(h.link.Supervisor.Live()))
	}
	calledOff()
	waitFor(t, func() bool { return len(h.link.Supervisor.Live()) == 1 }, "not started once the restart was off")
}
