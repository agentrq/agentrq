// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const lineRequest = "acp1:line:s1:c1"

// writes has every write of a card that says status go through how, which gets
// the write itself.
func (m *moving) writes(status string, how func(write func() error) error) {
	next := m.ps.updateMessageMetadata
	m.ps.updateMessageMetadata = func(ctx context.Context, task, id int64, md any) error {
		write := func() error { return next(ctx, task, id, md) }
		if update, _ := md.(map[string]any); update["status"] != status {
			return write()
		}
		return how(write)
	}
}

// An allow that is stored although its write failed: nobody has it, so the
// person can answer again, on the buttons too, and the agent hears that.
func TestAnAllowStoredThoughItsWriteFailed(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	for _, second := range []string{"allow", "deny"} {
		for _, waits := range []bool{false, true} {
			m := newMoving(t)
			link := &fakeLink{id: lineID}
			m.ps.AttachAgentLink(lineLink{link})
			m.asked(t)
			failed := false
			m.writes("allow", func(write func() error) error {
				if err := write(); failed || err != nil {
					return err
				}
				failed = true
				return errNoDatabase
			})
			if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "allow")); !errors.Is(err, entity.ErrAnswerNotSaved) {
				t.Fatalf("answered %v", err)
			}
			if waits {
				eventually(t, "the card does not wait again", func() bool { return m.card(t, 5)["status"] == "pending" })
			}
			if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, second)); err != nil {
				t.Fatalf("answered again: %v", err)
			}
			if told := link.told(); !slices.Equal(told, []string{lineRequest + "=" + second}) {
				t.Errorf("the agent heard %q, want %s", told, second)
			}
			time.Sleep(20 * time.Millisecond) // nothing takes this one back
			if md := m.card(t, 5); md["status"] != second {
				t.Errorf("the card is %v, want %s", md, second)
			}
		}
	}
}

// An allow that is stored although its write failed is nobody's, also to the
// connection that takes the turn over.
func TestATurnTakenOverHearsNoAllowThatWasNotSaved(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.asked(t)
	m.writes("pending", func(func() error) error { return errNoDatabase })
	m.writes("allow", func(write func() error) error {
		if err := write(); err != nil {
			return err
		}
		return errNoDatabase
	})
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "allow")); !errors.Is(err, entity.ErrAnswerNotSaved) {
		t.Fatalf("answered %v", err)
	}
	if id, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); id == "" || b != "" {
		t.Errorf("the agent hears %q, %q, want it to wait", id, b)
	}
}

// A second allow that fails does not have the first one, stored although its
// write failed, taken for another's: the card waits again.
func TestTwoUnsavedAllowsLeaveTheCardWaiting(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.asked(t)
	var away atomic.Bool
	away.Store(true)
	m.writes("pending", func(write func() error) error {
		if away.Load() {
			return errNoDatabase
		}
		return write()
	})
	first := true
	m.writes("allow", func(write func() error) error {
		if first {
			first = false
			if err := write(); err != nil {
				return err
			}
		}
		return errNoDatabase
	})
	for range 2 {
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "allow")); !errors.Is(err, entity.ErrAnswerNotSaved) {
			t.Fatalf("answered %v", err)
		}
	}
	away.Store(false)
	eventually(t, "the card does not wait again", func() bool { return m.card(t, 5)["status"] == "pending" })
}

// A card its task closed stays closed, whatever answer it still carries.
func TestAClosedCardOfAnUnsavedAllowStaysClosed(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	m := newMoving(t)
	m.ps.AttachAgentLink(lineLink{&fakeLink{id: lineID}})
	m.asked(t)
	m.writes("pending", func(func() error) error { return errNoDatabase })
	m.writes("allow", func(write func() error) error {
		if err := write(); err != nil {
			return err
		}
		return errNoDatabase
	})
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "allow")); !errors.Is(err, entity.ErrAnswerNotSaved) {
		t.Fatalf("answered %v", err)
	}
	if err := m.ps.updateMessageMetadata(ctx, 42, 5, map[string]any{"status": "deny", messageMetadataClosed: "completed"}); err != nil {
		t.Fatal(err)
	}
	if _, b := m.ps.TakenRequest(ctx, lineID, m.turn, "s1:c1", lsCall, noWait); b != "deny" {
		t.Errorf("the agent hears %q, want deny", b)
	}
}

// A no that cannot be saved over an allow the card may still say is not taken
// for given: the card would go on saying Allowed, for another server to act on.
func TestANoThatCannotBeSavedOverAnUnsavedAllow(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	m := newMoving(t)
	link := &fakeLink{id: lineID}
	m.ps.AttachAgentLink(lineLink{link})
	m.asked(t)
	var away atomic.Bool
	away.Store(true)
	for _, status := range []string{"pending", "deny"} {
		m.writes(status, func(write func() error) error {
			if away.Load() {
				return errNoDatabase
			}
			return write()
		})
	}
	m.writes("allow", func(write func() error) error {
		if err := write(); err != nil {
			return err
		}
		return errNoDatabase
	})
	for _, answer := range []string{"allow", "deny"} {
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, answer)); !errors.Is(err, entity.ErrAnswerNotSaved) {
			t.Fatalf("%s answered %v", answer, err)
		}
	}
	if told := link.told(); len(told) != 0 {
		t.Fatalf("the agent heard %q", told)
	}
	away.Store(false)
	eventually(t, "the card does not wait again", func() bool { return m.card(t, 5)["status"] == "pending" })
	if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "deny")); err != nil {
		t.Fatal(err)
	}
	if told := link.told(); !slices.Equal(told, []string{lineRequest + "=deny"}) {
		t.Errorf("the agent heard %q", told)
	}
}

// A card that cannot be put back to waiting is put back later, and until then
// its answer is not taken for another server's.
func TestACardThatCannotWaitAgainYet(t *testing.T) {
	retrySoon(t)
	ctx := context.Background()
	for _, back := range []bool{false, true} {
		m := newMoving(t)
		m.ps.AttachAgentLink(refusingLink{lineLink{&fakeLink{id: lineID}}})
		m.ps.routed = false // no other server is to have it
		m.asked(t)
		fails := 8
		m.writes("pending", func(write func() error) error {
			if fails--; fails >= 0 {
				return errNoDatabase
			}
			return write()
		})
		if err := m.ps.SendPermissionVerdict(ctx, byID(42, lineRequest, "allow")); !errors.Is(err, ErrVerdictHeld) {
			t.Fatalf("answered %v", err)
		}
		if back {
			eventually(t, "the card does not wait again", func() bool { return m.card(t, 5)["status"] == "pending" })
		}
		call := m.ps.callsWhere(func(*permissionCall) bool { return true })[0]
		call.lock(nil)
		if _, settled := m.ps.settleFromCard(ctx, call); settled || call.end != callOpen {
			t.Error("its own answer ended the request")
		}
		call.unlock()
	}
}

// A card that cannot be read is not written either, and an answer of somebody
// else's stays.
func TestTakingBackOnlyWhatWasGivenHere(t *testing.T) {
	retrySoon(t)
	m := newMoving(t)
	m.line()
	m.asked(t)
	call := m.ps.callsWhere(func(*permissionCall) bool { return true })[0]
	call.tried = []time.Time{time.Now()}
	_ = m.ps.updateMessageMetadata(context.Background(), 42, 5, map[string]any{"status": "allow", messageMetadataAnswered: time.Now().Add(time.Second)})
	m.mu.Lock()
	m.readErr = errNoDatabase
	m.mu.Unlock()
	m.ps.takeBackLater(call)
	time.Sleep(20 * time.Millisecond)
	m.mu.Lock()
	m.readErr = nil
	m.mu.Unlock()
	eventually(t, "still trying", func() bool {
		call.lock(nil)
		defer call.unlock()
		return len(call.tried) == 0
	})
	if md := m.card(t, 5); md["status"] != "allow" {
		t.Errorf("the card is %v", md)
	}
}

// What has nobody else to do it is tried for longer than a moment, until it is
// done or the server stops.
func TestTryingAgain(t *testing.T) {
	retrySoon(t) // which puts sayAgain back
	sayAgain = 100 * time.Microsecond
	ps, tries, done := &WorkspaceServer{}, 0, make(chan bool)
	ps.tryAgain("test", func() bool {
		if tries++; tries < 20 {
			return false
		}
		close(done)
		return true
	})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("gave up")
	}

	stopping := make(chan struct{})
	close(stopping)
	ps = &WorkspaceServer{stopping: stopping}
	sayAgain = time.Hour
	ps.tryAgain("test", func() bool { t.Error("tried as the server stops"); return true })

	ps, sayAgain = &WorkspaceServer{}, time.Microsecond
	ended := make(chan int, sayTries+1)
	ps.tryAgain("test", func() bool { ended <- 1; return false })
	eventually(t, "it does not try for long", func() bool { return len(ended) == sayTries })
	time.Sleep(5 * time.Millisecond)
	if len(ended) != sayTries {
		t.Error("it never ends")
	}
}
