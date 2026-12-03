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
