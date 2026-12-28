// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// What a native agent makes is work of the task whose turn it runs: the server
// starts its turns, so the agent need not say which task it is on.
func TestANativeAgentIsAtWorkOnItsTurnsTask(t *testing.T) {
	b := newTaskBoard(t)
	status := map[int64]string{9: "paused"}
	b.ps.getTask = func(_ context.Context, id int64) (entity.Task, error) {
		if id == 8 {
			return entity.Task{}, errors.New("database unavailable")
		}
		return entity.Task{ID: id, Status: status[id]}, nil
	}
	for _, id := range []string{"acp1:a", "acp1:b"} { // two agents of one token
		b.ps.AttachAgentLink(&fakeLink{id: id, token: "tok"})
	}
	call := func(token, link string) *mcp.CallToolRequest {
		req := callOn(b.ss)
		req.Extra = &mcp.RequestExtra{Header: http.Header{"Authorization": {"Bearer " + token}}}
		if link != "" {
			req.Extra.Header.Set(agentlink.LinkHeader, link)
		}
		return req
	}
	turn := func(link string, id int64) { _ = b.ps.MarkTaskOngoing(t.Context(), link, id) }
	want := func(what string, req *mcp.CallToolRequest, id int64) {
		t.Helper()
		if at := attribution.AtOf(b.ps.atWork(t.Context(), req)); at.TaskID != id {
			t.Errorf("%s: at work on %d, want %d", what, at.TaskID, id)
		}
	}
	own := call("tok", "acp1:a")

	want("before any turn", own, 0)
	turn("acp1:a", 1)
	want("its first turn", own, 1)
	b.ps.takeUp(own, entity.Task{ID: 2})
	want("a task it took up itself since", own, 2)
	turn("acp1:a", 3)
	want("its next turn", own, 3)
	turn("acp1:b", 4)
	want("another agent's turn", own, 3)
	b.ps.moveSession(b.ss.ID(), b.ps.placeOf(b.ss.ID()), 5)
	want("a reply in another task", own, 3)
	turn("acp1:a", 9)
	want("a paused task, which is not prompted", own, 3)
	turn("acp1:a", 8)
	want("a task that cannot be read, prompted all the same", own, 8)

	want("a connection that names no link", call("tok", ""), 5)
	want("one that names a link of another token", call("other", "acp1:a"), 5)
	want("one that names a link not there", call("tok", "acp1:c"), 5)

	b.ps.DetachAgentLink(t.Context(), "acp1:a")
	want("once the link is gone", own, 5)
	turn("acp1:a", 6)
	if _, kept := b.ps.linkTurns["acp1:a"]; kept {
		t.Error("a link that is gone still has a turn")
	}
}
