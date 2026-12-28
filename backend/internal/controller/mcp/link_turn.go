// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// linkTurn is the task a link started its last turn for, and the take ups there
// had been by then.
type linkTurn struct {
	taskID  int64
	takeUps uint64
}

// turnStarted notes the task an attached link starts a turn for.
func (ps *WorkspaceServer) turnStarted(linkID string, taskID int64) {
	ps.sessionTasksMu.RLock()
	turn := linkTurn{taskID: taskID, takeUps: ps.takeUps}
	ps.sessionTasksMu.RUnlock()
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if !slices.ContainsFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == linkID }) {
		return
	}
	if ps.linkTurns == nil {
		ps.linkTurns = map[string]linkTurn{}
	}
	ps.linkTurns[linkID] = turn
}

// workOf is the task that what a tool call makes is work of, 0 for none: the
// one its session is on. A native agent's tools session is on the task of its
// link's turn, which the server starts, until it takes up another itself.
func (ps *WorkspaceServer) workOf(req *mcp.CallToolRequest) int64 {
	sessID := sessionIDOf(req)
	on := ps.placeOf(sessID).taskID
	turn := ps.turnOf(req)
	if turn.taskID == 0 {
		return on
	}
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	if slices.ContainsFunc(ps.sessionTaken[sessID], func(k takenTask) bool { return k.n > turn.takeUps }) {
		return on
	}
	return turn.taskID
}

// turnOf is the last turn of the link a tool call names, which must be attached
// with the token the call presented.
func (ps *WorkspaceServer) turnOf(req *mcp.CallToolRequest) linkTurn {
	if req == nil || req.Extra == nil {
		return linkTurn{}
	}
	id := req.Extra.Header.Get(agentlink.LinkHeader)
	token, _ := strings.CutPrefix(req.Extra.Header.Get("Authorization"), "Bearer ")
	if l, ok := ps.agentLink(id); !ok || token == "" || l.Token() != token {
		return linkTurn{}
	}
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	return ps.linkTurns[id]
}
