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
	want("another session's turn: the agent's last", own, 4)
	want("that session", other, 4)
	b.ps.noteMessaged(entity.Task{ID: 6})
	want("a person's message in another task", other, 4)
	turn("acp1:b/1", 7)
	want("another agent's turn", own, 4)

	want("a connection that names no session", call(callOn(b.ss), "tok", ""), 5)
	want("one that names a session of another token", call(callOn(b.ss), "other", "acp1:a/1"), 5)
	want("one that names a link not there", call(callOn(b.ss), "tok", "acp1:c/1"), 5)
	want("one that names a session not prompted", call(callOn(b.ss), "tok", "acp1:a/9"), 4)

	b.ps.DetachAgentLink(t.Context(), "acp1:a")
	want("once the link is gone", own, 5)
	turn("acp1:a/1", 8)
	b.ps.ToolsOpening("acp1:a", "acp1:a/3")
	b.ps.TurnGivenUp("acp1:a", "acp1:a/1")
	if len(b.ps.linkWork) != 1 || b.ps.linkWork["acp1:b"].turn.taskID != 7 {
		t.Errorf("work kept: %v, want the other agent's", b.ps.linkWork)
	}
	b.ps.TurnStarted("acp1:b", "", 9) // a session another server opened
	want("a turn in a session another server opened", call(callOn(b.ss), "tok", "acp1:b/1"), 9)
}

// An agent may keep one tools connection for all its sessions, which then sends
// the name of the session opened last from every one. So the turn prompted last
// decides, and a session's name only for a turn given up on, which may still be
// at work, once another session was opened after it.
func TestOnlyATurnGivenUpKeepsItsOwnTask(t *testing.T) {
	b := newTaskBoard(t)
	b.ps.AttachAgentLink(&fakeLink{id: "acp1:a", token: "tok"})
	want := func(what, session string, id int64) {
		t.Helper()
		req := callOn(b.ss)
		req.Extra = &mcp.RequestExtra{Header: http.Header{"Authorization": {"Bearer tok"}}}
		req.Extra.Header.Set(agentlink.SessionHeader, session)
		if at := attribution.AtOf(b.ps.atWork(t.Context(), req)); at.TaskID != id {
			t.Errorf("%s: at work on %d, want %d", what, at.TaskID, id)
		}
	}
	open := func(session string) { b.ps.ToolsOpening("acp1:a", session) }
	turn := func(session string, id int64) { b.ps.TurnStarted("acp1:a", session, id) }
	giveUp := func(session string) { b.ps.TurnGivenUp("acp1:a", session) }

	open("acp1:a/1")
	turn("acp1:a/1", 1)
	open("acp1:a/2")
	turn("acp1:a/2", 2)
	want("a stopped turn that was answered", "acp1:a/1", 2)

	turn("acp1:a/1", 3)
	want("an earlier session prompted again, over one connection", "acp1:a/2", 3)
	giveUp("acp1:a/2")
	want("giving up on a turn not prompted last", "acp1:a/2", 3)

	giveUp("acp1:a/1")
	want("given up, and nothing prompted since", "acp1:a/1", 3)
	turn("acp1:a/2", 4)
	want("given up and still at work", "acp1:a/1", 3)
	want("the turn prompted since", "acp1:a/2", 4)

	giveUp("acp1:a/2")
	turn("acp1:a/1", 5)
	want("prompted again, it is at work on that", "acp1:a/1", 5)
	want("given up, but opened last: one connection's name", "acp1:a/2", 5)
	open("acp1:a/3")
	want("the same once another was opened", "acp1:a/2", 4)

	b.ps.DetachAgentLink(t.Context(), "acp1:a")
	if len(b.ps.linkWork) != 0 {
		t.Errorf("work kept for a link that is gone: %v", b.ps.linkWork)
	}
}
