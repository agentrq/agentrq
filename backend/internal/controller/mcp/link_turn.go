// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"slices"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// linkTurn is the task a link's session was prompted for, and the take ups
// there had been by then.
type linkTurn struct {
	taskID  int64
	takeUps uint64
}

// linkWork is what the sessions of a link's agent are at work on.
type linkWork struct {
	opened   string              // the session opened last, by its tools name
	prompted string              // the session prompted last
	turn     linkTurn            // and its turn
	givenUp  map[string]linkTurn // stopped turns no longer waited for, by tools name
}

// linkOfTools is the link whose session toolsID names.
func linkOfTools(toolsID string) string {
	link, _, _ := strings.Cut(toolsID, "/")
	return link
}

// ToolsOpening notes the session an attached link is about to open.
func (ps *WorkspaceServer) ToolsOpening(linkID, toolsID string) {
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if w := ps.workLocked(linkID); w != nil {
		w.opened = toolsID
	}
}

// TurnStarted notes the task a session of an attached link is prompted for.
func (ps *WorkspaceServer) TurnStarted(linkID, toolsID string, taskID int64) {
	ps.sessionTasksMu.RLock()
	turn := linkTurn{taskID: taskID, takeUps: ps.takeUps}
	ps.sessionTasksMu.RUnlock()
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if w := ps.workLocked(linkID); w != nil {
		w.prompted, w.turn = toolsID, turn
		delete(w.givenUp, toolsID)
	}
}

// TurnGivenUp notes that the turn just prompted was stopped and is no longer
// waited for, though its session may still be at work.
func (ps *WorkspaceServer) TurnGivenUp(linkID, toolsID string) {
	ps.linksMu.Lock()
	defer ps.linksMu.Unlock()
	if w := ps.workLocked(linkID); w != nil && w.prompted == toolsID {
		if w.givenUp == nil {
			w.givenUp = map[string]linkTurn{}
		}
		w.givenUp[toolsID] = w.turn
	}
}

// workLocked is the attached link's work, nil for a link not there. The caller
// holds linksMu for writing.
func (ps *WorkspaceServer) workLocked(linkID string) *linkWork {
	if !slices.ContainsFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == linkID }) {
		return nil
	}
	if ps.linkWork == nil {
		ps.linkWork = map[string]*linkWork{}
	}
	w := ps.linkWork[linkID]
	if w == nil {
		w = &linkWork{}
		ps.linkWork[linkID] = w
	}
	return w
}

// workOf is the task that what a tool call makes is work of, 0 for none: the
// one its session is on. A native agent's is the one the server prompted it
// for, until it takes up another itself; a reply elsewhere is none, though it
// moves where a session's requests are shown.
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

// turnOf is the turn a tool call is made in, of the link it names, which must be
// attached with the token the call presented: the turn the link was prompted
// for last. The session named decides only for a turn given up on, and never
// when it is the one opened last: an agent that keeps one tools connection for
// all its sessions sends that name from every one of them.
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
	w := ps.linkWork[linkOfTools(id)]
	if w == nil {
		return linkTurn{}
	}
	if turn, ok := w.givenUp[id]; ok && id != w.opened {
		return turn
	}
	return w.turn
}
