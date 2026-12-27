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
	"testing"
	"time"

	"github.com/agentrq/agentrq/daemon/internal/pty"
	"github.com/agentrq/agentrq/daemon/internal/restore"
	"github.com/agentrq/agentrq/daemon/internal/supervisor"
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
	note, err := restore.Take(rig.state, time.Now())
	if err != nil || len(note.Sessions) != 1 || note.Sessions[0].ID != 1 {
		t.Errorf("note = %+v, %v; want only the one that stopped", note.Sessions, err)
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
