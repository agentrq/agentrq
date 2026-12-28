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

// linkTurn is the task a link's session was prompted for last, and the take ups
// there had been by then.
type linkTurn struct {
	taskID  int64
	takeUps uint64
}

// linkOfTools is the link whose session toolsID names.
func linkOfTools(toolsID string) string {
	link, _, _ := strings.Cut(toolsID, "/")
	return link
}

// TurnStarted notes the task a session of an attached link is prompted for.
func (ps *WorkspaceServer) TurnStarted(linkID, toolsID string, taskID int64) {
	ps.sessionTasksMu.RLock()
	turn := linkTurn{taskID: taskID, takeUps: ps.takeUps}
	ps.sessionTasksMu.RUnlock()
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if linkOfTools(toolsID) != linkID || !slices.ContainsFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == linkID }) {
		return
	}
	if ps.linkTurns == nil {
		ps.linkTurns = map[string]linkTurn{}
	}
	ps.linkTurns[toolsID] = turn
}

// workOf is the task that what a tool call makes is work of, 0 for none: the
// one its session is on. A native agent's is the one the server prompted its
// session for, until the agent takes up another itself; a reply elsewhere is
// none, though it moves where a session's requests are shown.
func (ps *WorkspaceServer) workOf(req *mcp.CallToolRequest) int64 {
	sessID, turn := sessionIDOf(req), ps.turnOf(req)
	ps.sessionTasksMu.RLock()
	defer ps.sessionTasksMu.RUnlock()
	if turn.taskID == 0 {
		return ps.placeLocked(sessID).taskID
	}
	// The take ups kept under no session are people's messages.
	if taken := ps.sessionTaken[sessID]; sessID != "" && len(taken) > 0 && taken[len(taken)-1].n > turn.takeUps {
		return taken[len(taken)-1].id
	}
	return turn.taskID
}

// turnOf is the last turn of the session a tool call names, whose link must be
// attached with the token the call presented.
func (ps *WorkspaceServer) turnOf(req *mcp.CallToolRequest) linkTurn {
	if req == nil || req.Extra == nil {
		return linkTurn{}
	}
	id := req.Extra.Header.Get(agentlink.SessionHeader)
	token, _ := strings.CutPrefix(req.Extra.Header.Get("Authorization"), "Bearer ")
	if l, ok := ps.agentLink(linkOfTools(id)); !ok || token == "" || l.Token() != token {
		return linkTurn{}
	}
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	return ps.linkTurns[id]
}
