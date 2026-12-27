// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

func TestATaskClosedWhileItWaitedIsNotStarted(t *testing.T) {
	handed := func(l agentlink.Link, taskID int64) {
		l.DeliverTask(agentlink.WithHandOver(context.Background(), "notstarted"), taskID, "go")
	}

	t.Run("behind another turn", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		l.DeliverTask(context.Background(), 42, "go")
		first := a.expect("session/prompt")
		handed(l, 43)
		rec.read(func() { rec.goneTasks = map[int64]bool{43: true} })
		a.answer(first, `{"stopReason":"end_turn"}`)
		a.quiet()
		rec.read(func() {
			if len(rec.ongoing) != 1 {
				t.Errorf("marked ongoing: %v, want 42 alone", rec.ongoing)
			}
		})
	})

	t.Run("while its session opens", func(t *testing.T) {
		rec := &recorder{}
		a := startAgent(t, rec)
		l := a.readyAsking(rec)
		a.turn(rec, l, 42, "sess-1", "end_turn")
		handed(l, 43)
		opening := a.expect("session/new")
		rec.read(func() { rec.goneTasks = map[int64]bool{43: true} })
		a.answer(opening, `{"sessionId":"sess-2"}`)
		a.quiet()
		rec.read(func() {
			if len(rec.ongoing) != 1 {
				t.Errorf("marked ongoing: %v, want 42 alone", rec.ongoing)
			}
		})
	})
}
