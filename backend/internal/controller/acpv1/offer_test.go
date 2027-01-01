// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A task made as its agent connects is offered to it and pushed, in other words:
// the second must not wait in the queue and run as a turn of its own.
func TestATaskOfferedAndPushedRunsOnce(t *testing.T) {
	offered := agentlink.WithTaskOffer(context.Background(), "do it")
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.readyAsking(rec)

	l.DeliverTask(offered, 43, "Next assigned task")
	first := a.expect("session/prompt")
	l.DeliverTask(offered, 43, "[Task] the push at creation")
	a.answer(first, `{"stopReason":"end_turn"}`)
	a.quiet()

	// Once the turns are over, an offer is taken again.
	l.DeliverTask(offered, 43, "offered again")
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	a.quiet()
}

func TestTheQueueDropsOnlyASecondOfferItStillHolds(t *testing.T) {
	q := newTurnQueue(func(delivery) {}, func() {})
	offer := func(content string) uint64 { return q.queue(delivery{taskID: 1, content: content, offer: true}) }

	if q.deliver(1, "a person's message", "", []int64{5}); offer("the task") == 0 {
		t.Fatal("a message stands for the task")
	}
	if offer("the task again") != 0 {
		t.Fatal("taken twice")
	}
	q.deliver(1, "another message", "", []int64{6})
	if offer("the task, a third time") != 0 {
		t.Fatal("taken again after a message")
	}
	edited := delivery{taskID: 1, content: "the task, edited", offer: true, brief: "another thing"}
	if q.queue(edited) == 0 {
		t.Fatal("an edited brief was dropped")
	}
	edited.content = "the edited task again"
	if q.queue(edited) != 0 {
		t.Fatal("the edited brief taken twice")
	}
	q.cancel(1)
	if offer("given back after a Stop") == 0 {
		t.Fatal("dropped for one that was stopped")
	}
}
