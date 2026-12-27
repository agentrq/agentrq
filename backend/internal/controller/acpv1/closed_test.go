// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// A turn queued for a closed account waits for it to be open, and goes with
// the connection if that ends first: its message then still waits in its row,
// for the next connection to be handed.
func TestAClosedAccountsAgentIsGivenNothing(t *testing.T) {
	shrink(t, &closedLook, 10*time.Millisecond)
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"idle-1"}`)

	rec.shut.Store(true)
	l.DeliverTask(context.Background(), 42, "go")
	a.quiet()

	rec.shut.Store(false)
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	rec.wait(t, func() bool { return rec.ends(42) == 1 })

	rec.shut.Store(true)
	l.DeliverTask(agentlink.WithMessages(context.Background(), 7), 42, "once more")
	a.control(`{"agentrqBridge":"exit","code":1}`)
	rec.wait(t, func() bool { return len(rec.detached) == 1 })
	rec.read(func() {
		if len(rec.has) != 0 {
			t.Errorf("the agent is said to have %v", rec.has)
		}
	})
}
