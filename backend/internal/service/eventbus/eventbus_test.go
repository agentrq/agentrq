// Copyright 2026 Contextual, Inc. https://agentrq.com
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
		ch := bus.Subscribe(workspaceID, "")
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
		ch := bus.Subscribe(workspaceID, "")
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
	ws := bus.Subscribe(7, "")
	user := bus.Subscribe(0, "u1")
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
	bus.Forward(func(workspaceID int64, userID string, data []byte) {
		got = append(got, forwarded{workspaceID, userID, string(data)})
	})
	if !bus.Forwarding() {
		t.Fatal("Forward set no forwarder")
	}
	ws := bus.Subscribe(7, "")
	defer bus.Unsubscribe(7, "", ws)
	bus.Publish(7, "u1", Event{Type: "task.updated", Payload: map[string]int{"n": 1}, TeamID: "t"})
	bus.PublishTransient(7, "u1", Event{Type: "agent.draft"})
	bus.Publish(7, "", Event{Type: "workspace.only"})
	user := bus.Subscribe(0, "u2")
	defer bus.Unsubscribe(0, "u2", user)
	bus.Publish(7, "u2", Event{Type: "here"})

	want := []forwarded{{7, "u1", `{"type":"task.updated","payload":{"n":1},"teamId":"t"}`}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("forwarded %+v", got)
	}
	if len(ws) != 4 || len(user) != 1 {
		t.Errorf("local subscribers got %d and %d events", len(ws), len(user))
	}
}

// A delivered event reaches the subscribers here as it came, and is never
// forwarded again, even with no account stream here.
func TestDeliverIsLocalOnly(t *testing.T) {
	bus := New()
	bus.Forward(func(int64, string, []byte) { t.Error("a delivered event was forwarded") })
	ws := bus.Subscribe(7, "")
	defer bus.Unsubscribe(7, "", ws)
	user := bus.Subscribe(0, "u1")
	defer bus.Unsubscribe(0, "u1", user)

	bus.Deliver(7, "u1", []byte(`{"type":"x"}`))
	bus.Deliver(7, "u2", []byte(`{"type":"y"}`))
	bus.Deliver(0, "", []byte(`{"type":"z"}`))
	if got := string(<-user); got != "data: {\"type\":\"x\"}\n\n" {
		t.Errorf("user got %q", got)
	}
	if len(ws) != 2 {
		t.Errorf("workspace got %d events", len(ws))
	}
}
