// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package eventbus

import (
	"bytes"
	"testing"
)

func TestEventBus(t *testing.T) {
	bus := New()
	workspaceID := int64(123)

	t.Run("SubscribeAndPublish", func(t *testing.T) {
		ch := bus.Subscribe(workspaceID, "", "")
		evt := Event{Type: "test", Payload: "data"}

		go bus.Publish(workspaceID, "", evt)

		msg := <-ch
		if !bytes.Contains(msg, []byte(`"type":"test"`)) {
			t.Errorf("unexpected message: %s", string(msg))
		}

		bus.Unsubscribe(workspaceID, "", ch)
	})

	t.Run("UnsubscribeNonExistent", func(t *testing.T) {
		ch := make(chan []byte)
		bus.Unsubscribe(999, "", ch) // should not panic
	})

	t.Run("SlowConsumer", func(t *testing.T) {
		ch := bus.Subscribe(workspaceID, "", "")
		// fill the buffer (32)
		for i := 0; i < 35; i++ {
			bus.Publish(workspaceID, "", Event{Type: "drop"})
		}
		// Should not block
		bus.Unsubscribe(workspaceID, "", ch)
	})

	t.Run("MarshalError", func(t *testing.T) {
		// Circular reference or unsupported type to force marshal error
		evt := Event{Type: "error", Payload: make(chan int)}
		bus.Publish(workspaceID, "", evt) // should just return early

	})
}

// A burst of transient events fills half a slow subscriber's buffer at most:
// the stored events after it still get through.
func TestPublishTransientLeavesRoom(t *testing.T) {
	bus := New()
	ws := bus.Subscribe(7, "u1", "u1")
	user := bus.Subscribe(0, "u1", "u1")
	for i := 0; i < 100; i++ {
		bus.PublishTransient(7, "u1", Event{Type: "agent.draft"})
	}
	for _, ch := range []chan []byte{ws, user} {
		if len(ch) != cap(ch)/2 {
			t.Fatalf("transient events queued %d of %d", len(ch), cap(ch))
		}
	}
	for i := 0; i < cap(ws)/2; i++ {
		bus.Publish(7, "u1", Event{Type: "reply.received"})
	}
	for _, ch := range []chan []byte{ws, user} {
		if len(ch) != cap(ch) {
			t.Fatalf("stored events queued %d of %d", len(ch), cap(ch))
		}
		var last []byte
		for len(ch) > 0 {
			last = <-ch
		}
		if !bytes.Contains(last, []byte(`"reply.received"`)) {
			t.Fatalf("the last event is %s", last)
		}
	}
}

// funcForwarder forwards with its func; every user but "here" is elsewhere.
type funcForwarder func(workspaceID int64, userID string, data []byte)

func (funcForwarder) Elsewhere(userID string) bool { return userID != "here" }
func (f funcForwarder) Offer(workspaceID int64, userID string, data []byte) {
	f(workspaceID, userID, data)
}

type forwarded struct {
	workspaceID int64
	userID      string
	data        string
}

// Off, nothing is forwarded; on, only a stored event for a user with no
// account stream here is, with the workspace and the event as published.
func TestForwardOnlyWhatHasNoStreamHere(t *testing.T) {
	bus := New()
	bus.Publish(7, "u1", Event{Type: "off"}) // no forwarder: as before
	if bus.Forwarding() {
		t.Fatal("a new bus forwards")
	}

	var got []forwarded
	bus.Forward(funcForwarder(func(workspaceID int64, userID string, data []byte) {
		got = append(got, forwarded{workspaceID, userID, string(data)})
	}))
	if !bus.Forwarding() {
		t.Fatal("Forward set no forwarder")
	}
	ws := bus.Subscribe(7, "u1", "u1")
	defer bus.Unsubscribe(7, "u1", ws)
	bus.Publish(7, "u1", Event{Type: "task.updated", Payload: map[string]int{"n": 1}, Scope: "t"})
	bus.PublishTransient(7, "u1", Event{Type: "agent.draft"})
	bus.Publish(7, "", Event{Type: "workspace.only"})
	user := bus.Subscribe(0, "u2", "u2")
	defer bus.Unsubscribe(0, "u2", user)
	bus.Publish(7, "u2", Event{Type: "here"})

	want := []forwarded{{7, "u1", `{"type":"task.updated","payload":{"n":1},"teamId":"t"}`}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("forwarded %+v", got)
	}
	if len(ws) != 3 || len(user) != 1 {
		t.Errorf("local subscribers got %d and %d events", len(ws), len(user))
	}
}

// A delivered event reaches the subscribers here as it came, and is never
// forwarded again, even with no account stream here.
func TestDeliverIsLocalOnly(t *testing.T) {
	bus := New()
	bus.Forward(funcForwarder(func(int64, string, []byte) { t.Error("a delivered event was forwarded") }))
	ws := bus.Subscribe(7, "u1", "u1")
	defer bus.Unsubscribe(7, "u1", ws)
	user := bus.Subscribe(0, "u1", "u1")
	defer bus.Unsubscribe(0, "u1", user)

	bus.Deliver(7, "u1", []byte(`{"type":"x"}`))
	bus.Deliver(7, "u2", []byte(`{"type":"y"}`))
	bus.Deliver(0, "", []byte(`{"type":"z"}`))
	if got := string(<-user); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("user got %q", got)
	}
	if len(ws) != 1 {
		t.Errorf("workspace got %d events", len(ws))
	}
}

// Off, only an account stream here is listening; with a forwarder, a user
// elsewhere is too, and the cluster as a whole always is.
func TestListening(t *testing.T) {
	bus := New()
	if bus.Listening("u1") || bus.AnyListening() {
		t.Error("off: listening with no stream open")
	}
	ch := bus.Subscribe(0, "here", "here")
	if !bus.Listening("here") || !bus.AnyListening() || bus.Listening("u1") {
		t.Error("off: a stream here is not listening, or another user is")
	}
	bus.Unsubscribe(0, "here", ch)
	bus.Forward(funcForwarder(func(int64, string, []byte) {}))
	if !bus.Listening("u1") || bus.Listening("here") || !bus.AnyListening() {
		t.Error("on: wrong answer for a user elsewhere, or one owned here with no stream")
	}
}

func TestCloseUserEndsTheirStreamsAlone(t *testing.T) {
	b := New()
	mine := map[chan []byte]int64{b.Subscribe(0, "u", "u"): 0, b.Subscribe(0, "u", "u"): 0, b.Subscribe(7, "u", "u"): 7}
	other, beside := b.Subscribe(0, "v", "v"), b.Subscribe(7, "v", "v")
	b.CloseUser("u")
	for ch, workspace := range mine {
		if _, open := <-ch; open {
			t.Errorf("a stream of the user's on %d is still open", workspace)
		}
		b.Unsubscribe(workspace, "u", ch) // as its handler does on the way out
	}
	b.Publish(7, "v", Event{})
	b.Publish(0, "v", Event{})
	if b.UserSubscribed("u") || !b.UserSubscribed("v") || len(other) != 2 || len(beside) != 1 {
		t.Errorf("another user's streams got %d and %d events, want 2 and 1", len(other), len(beside))
	}
}

// Every stream hears a broadcast, whoever's, and it takes no room a stored
// event needs.
func TestBroadcast(t *testing.T) {
	bus := New()
	streams := []chan []byte{bus.Subscribe(7, "u1", "u1"), bus.Subscribe(0, "u1", "u1"), bus.Subscribe(0, "u2", "u2")}
	bus.Broadcast(Event{Type: "x", Payload: func() {}}) // cannot be written
	for range 100 {
		bus.Broadcast(Event{Type: "server.databaseAway"})
	}
	for i, ch := range streams {
		if len(ch) != cap(ch)/2 {
			t.Fatalf("stream %d holds %d of %d", i, len(ch), cap(ch))
		}
		if got, want := string(<-ch), "data: {\"type\":\"server.databaseAway\",\"payload\":null}\n\n"; got != want {
			t.Errorf("stream %d heard %q", i, got)
		}
	}
}

// A person watching another account is closed with either, and with neither's
// other streams.
func TestCloseUserEndsAStreamByPersonAndByAccount(t *testing.T) {
	for _, deleted := range []string{"person", "account"} {
		b := New()
		mine, beside := b.Subscribe(0, "person", "account"), b.Subscribe(7, "person", "account")
		own := map[string]chan []byte{"person": b.Subscribe(0, "person", "person"), "account": b.Subscribe(0, "account", "account")}
		b.CloseUser(deleted)
		for _, ch := range []chan []byte{mine, beside, own[deleted]} {
			select {
			case _, open := <-ch:
				if open {
					t.Errorf("%s deleted: a stream got an event", deleted)
				}
			default:
				t.Errorf("%s deleted: a stream is still open", deleted)
			}
		}
		b.Publish(7, "person", Event{})
		b.Publish(0, "account", Event{})
		for who, ch := range own {
			if who != deleted && len(ch) != 1 {
				t.Errorf("%s deleted: %s's own stream got %d events, want one", deleted, who, len(ch))
			}
		}
		b.Unsubscribe(0, "account", mine)
		b.Unsubscribe(7, "account", beside)
		if len(b.persons) != 0 {
			t.Errorf("%s deleted: %d persons still held", deleted, len(b.persons))
		}
	}
}

func TestUnsubscribeForgetsWhoWatched(t *testing.T) {
	b := New()
	b.Unsubscribe(0, "account", b.Subscribe(0, "person", "account"))
	if len(b.persons) != 0 {
		t.Errorf("%d persons still held", len(b.persons))
	}
}

// One that passed its check just before the deletion gets a closed stream.
func TestSubscribeAfterCloseUserIsClosed(t *testing.T) {
	b := New()
	b.CloseUser("gone")
	for _, ids := range [][2]string{{"gone", "gone"}, {"gone", "account"}, {"person", "gone"}} {
		ch := b.Subscribe(0, ids[0], ids[1])
		select {
		case <-ch:
		default:
			t.Errorf("%v: the stream is open", ids)
		}
		b.Unsubscribe(0, ids[1], ch) // as its handler does on the way out
	}
	if b.AnyUserSubscribed() || len(b.persons) != 0 {
		t.Error("a deleted account's stream was recorded")
	}
}

// A stream that left before the deletion is not kept by its list.
func TestCloseUserDropsTheEmptiedLists(t *testing.T) {
	b := New()
	mine, theirs := b.Subscribe(0, "u", "u"), b.Subscribe(1, "u", "u")
	b.Publish(1, "u", Event{Type: "t"})
	b.Unsubscribe(0, "u", mine)
	b.Unsubscribe(1, "u", theirs)
	other := b.Subscribe(2, "v", "v")
	b.CloseUser("u")
	if _, ok := b.userSubs["u"]; ok {
		t.Error("the account's list is kept")
	}
	if _, ok := b.workspaceSubs[1]; ok {
		t.Error("the workspace's list is kept")
	}
	if len(b.workspaceSubs[2]) != 1 {
		t.Error("another account's stream is gone")
	}
	b.Unsubscribe(2, "v", other)
}

// A stream opened before the workspace was moved to another account is still
// the last one's: what happens there since is not for it.
func TestAWorkspacesStreamIsItsAccountsAlone(t *testing.T) {
	b := New()
	before, after := b.Subscribe(1, "old", "old"), b.Subscribe(1, "new", "new")
	b.Publish(1, "new", Event{Type: "task.created"})
	b.Deliver(1, "new", []byte(`{}`))
	if len(before) != 0 || len(after) != 2 {
		t.Errorf("%d events to the account it left and %d to its own, want 0 and 2", len(before), len(after))
	}
	b.Publish(1, "", Event{Type: "task.created"})
	if len(before) != 1 || len(after) != 3 {
		t.Error("an event of no account's did not reach both")
	}
}
