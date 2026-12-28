// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package machine

import (
	"context"
	"errors"
	"testing"

	"github.com/agentrq/agentrq/daemon/wire"
)

// A server not told of a removal refuses once its last answer is old, to a
// connection taken from the registry before it too.
func TestNothingNewIsSentToAHeldMachine(t *testing.T) {
	ctx := context.Background()
	auth := &fakeAuth{}
	reg := NewRegistry("b")
	raw := &fakeConn{}
	s, err := NewSession(ctx, reg, auth, Identity{MachineID: 7, UserID: 5}, raw)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := reg.Get(7)
	if err != nil {
		t.Fatal(err)
	}
	frame := wire.Frame{Type: wire.TypeInput, SessionID: 1}
	old := func() {
		s.checking.Lock()
		s.checked = s.checked.Add(-checkedFor)
		s.checking.Unlock()
	}
	heldIs := func(held bool, err error) {
		auth.mu.Lock()
		auth.held, auth.heldErr = held, err
		auth.mu.Unlock()
	}

	heldIs(true, nil)
	if err := conn.Send(frame); err != nil || raw.count() != 1 {
		t.Fatalf("within the time an answer is good for: %v, %d", err, raw.count())
	}
	old()
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) || raw.count() != 1 {
		t.Fatalf("after it: %v, %d", err, raw.count())
	}
	if _, err := reg.Get(7); !errors.Is(err, ErrNotConnected) {
		t.Error("the other senders were not told")
	}
	// What ends something still goes.
	if err := reg.sendEnding(7, frame); err != nil || raw.count() != 2 {
		t.Errorf("an end: %v, %d", err, raw.count())
	}

	heldIs(false, nil)
	if err := conn.Send(frame); err != nil || raw.count() != 3 {
		t.Errorf("let in again: %v, %d", err, raw.count())
	}
	// Told here: no waiting for the answer to grow old.
	heldIs(true, nil)
	reg.HoldAccount(5)
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) {
		t.Errorf("held here: %v", err)
	}

	heldIs(true, ErrUnknownToken)
	if err := conn.Send(frame); !errors.Is(err, ErrNotConnected) {
		t.Errorf("a token renewed since: %v", err)
	}
	down := errors.New("down")
	heldIs(false, down)
	if err := conn.Send(frame); !errors.Is(err, down) || raw.count() != 3 {
		t.Errorf("not knowing: %v, %d", err, raw.count())
	}
}

type pinged struct {
	fakeConn
	n int
}

func (p *pinged) Ping() { p.n++ }

func TestAGatedConnectionIsPinged(t *testing.T) {
	reg := NewRegistry("a")
	raw := &pinged{}
	if _, err := NewSession(context.Background(), reg, &fakeAuth{}, Identity{MachineID: 7}, raw); err != nil {
		t.Fatal(err)
	}
	reg.Recheck(7)
	if raw.n != 1 {
		t.Errorf("pinged %d times", raw.n)
	}
}
