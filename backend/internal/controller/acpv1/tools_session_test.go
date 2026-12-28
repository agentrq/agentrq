// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// Each session's tools carry a name of their own, and each turn is told of
// under its session's, or one task's work would count as another's.
func TestEachSessionsToolsCarryItsName(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	name := func(m rpcMessage) string {
		t.Helper()
		var p newSessionRequest
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatal(err)
		}
		for _, h := range p.MCPServers[0].Headers {
			if h.Name == agentlink.SessionHeader {
				return h.Value
			}
		}
		t.Fatalf("no name in %s", m.Params)
		return ""
	}
	a.answer(a.expect("initialize"), string(fixture(t, "initialize.response.json")))
	opened := a.expect("session/new")
	first := name(opened)
	a.answer(opened, `{"sessionId":"s-1"}`)
	l := rec.link(t)

	l.DeliverTask(t.Context(), 42, "go")
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	l.DeliverTask(t.Context(), 43, "go")
	opened = a.expect("session/new")
	second := name(opened)
	a.answer(opened, `{"sessionId":"s-2"}`)
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)
	l.DeliverTask(t.Context(), 42, "again")
	a.answer(a.expect("session/prompt"), `{"stopReason":"end_turn"}`)

	link := "acp1:" + a.connID
	want := []string{link + " " + first + " 42", link + " " + second + " 43", link + " " + first + " 42"}
	rec.read(func() {
		if first == second || !slices.Equal(rec.turnsOf, want) {
			t.Errorf("turns told of as %q, want %q", rec.turnsOf, want)
		}
	})
}
