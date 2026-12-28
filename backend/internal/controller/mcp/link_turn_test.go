// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// What a native agent makes is work of the task the server prompted its session
// for, so the agent need not say which task it is on.
func TestANativeAgentIsAtWorkOnItsTurnsTask(t *testing.T) {
	b := newTaskBoard(t)
	for _, id := range []string{"acp1:a", "acp1:b"} { // two agents of one token
		b.ps.AttachAgentLink(&fakeLink{id: id, token: "tok"})
	}
	call := func(req *mcp.CallToolRequest, token, session string) *mcp.CallToolRequest {
		req.Extra = &mcp.RequestExtra{Header: http.Header{"Authorization": {"Bearer " + token}}}
		if session != "" {
			req.Extra.Header.Set(agentlink.SessionHeader, session)
		}
		return req
	}
	turn := func(session string, id int64) { b.ps.TurnStarted(session[:6], session, id) }
	want := func(what string, req *mcp.CallToolRequest, id int64) {
		t.Helper()
		if at := attribution.AtOf(b.ps.atWork(t.Context(), req)); at.TaskID != id {
			t.Errorf("%s: at work on %d, want %d", what, at.TaskID, id)
		}
	}
	own := call(callOn(b.ss), "tok", "acp1:a/1")
	other := call(&mcp.CallToolRequest{}, "tok", "acp1:a/2") // of an agent that keeps no MCP session
	replyIn := func(id int64) { b.ps.moveSession(b.ss.ID(), b.ps.placeOf(b.ss.ID()), id) }

	want("before any turn", own, 0)
	turn("acp1:a/1", 1)
	want("its first turn", own, 1)
	b.ps.takeUp(own, entity.Task{ID: 2})
	want("a task it took up itself since", own, 2)
	turn("acp1:a/1", 3)
	want("its next turn", own, 3)
	replyIn(5)
	want("a reply in another task", own, 3)
	b.ps.takeUp(own, entity.Task{ID: 3})
	replyIn(5)
	want("the same once it said it is on its own", own, 3)

	turn("acp1:a/2", 4)
	want("another session's turn, of the same agent", own, 3)
	want("that session", other, 4)
	b.ps.noteMessaged(entity.Task{ID: 6})
	want("a person's message in another task", other, 4)
	turn("acp1:b/1", 7)
	want("another agent's turn", own, 3)

	want("a connection that names no session", call(callOn(b.ss), "tok", ""), 5)
	want("one that names a session of another token", call(callOn(b.ss), "other", "acp1:a/1"), 5)
	want("one that names a link not there", call(callOn(b.ss), "tok", "acp1:c/1"), 5)
	want("one that names a session not prompted", call(callOn(b.ss), "tok", "acp1:a/9"), 5)

	b.ps.DetachAgentLink(t.Context(), "acp1:a")
	want("once the link is gone", own, 5)
	turn("acp1:a/1", 8)
	b.ps.TurnStarted("acp1:b", "", 8)         // a session another server opened
	b.ps.TurnStarted("acp1:b", "acp1:a/1", 8) // no session of its own
	if len(b.ps.linkTurns) != 1 || b.ps.linkTurns["acp1:b/1"].taskID != 7 {
		t.Errorf("turns kept: %v, want the other agent's", b.ps.linkTurns)
	}
}
