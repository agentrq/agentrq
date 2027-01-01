// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// restartSettle is how long a session that replaces a lost one is told nothing:
// Claude Code opens its push stream before it listens for answers, and drops
// one that comes in between. A test may shorten it.
var restartSettle = 2 * time.Second

// goneSession is a session whose client was told 404, and so starts a new one:
// still the same agent, which waits for the answers to what it asked before and
// never asks again.
type goneSession struct {
	client string
	at     time.Time
	next   string // the session it started instead, "" until it has
	moved  bool   // what waited for it is next's by now
}

// sessionGone notes that a session's client was told that it is no more.
func (ps *WorkspaceServer) sessionGone(sessID string, info mcp.SessionInfo) {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	for id, g := range ps.gone {
		if time.Since(g.at) > reconnectGrace {
			delete(ps.gone, id)
		}
	}
	if ps.gone[sessID] != nil {
		return
	}
	if ps.gone == nil {
		ps.gone = map[string]*goneSession{}
	}
	ps.gone[sessID] = &goneSession{client: info.ClientName, at: time.Now()}
}

// sessionStarted notes which lost session a new one replaces. With two lost by
// clients of one name nobody can say which, and what they asked stays where it
// is.
func (ps *WorkspaceServer) sessionStarted(sessID string, client *agentlink.ClientInfo) {
	if client == nil {
		return
	}
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	from := ""
	for id, g := range ps.gone {
		if g.next != "" || g.client != client.Name || time.Since(g.at) > reconnectGrace {
			continue
		}
		if from != "" {
			return
		}
		from = id
	}
	if from == "" {
		return
	}
	for id, g := range ps.gone {
		// One lost again before it took anything over passes that on.
		if id == from || g.next == from && !g.moved {
			g.next = sessID
		}
	}
}

// replaces lists the lost sessions whose waiting requests a session is yet to
// take over.
func (ps *WorkspaceServer) replaces(sessID string) (lost []string) {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	for id, g := range ps.gone {
		if g.next == sessID && !g.moved {
			lost = append(lost, id)
		}
	}
	return lost
}

// takeOverLost gives a session whose push stream opened what waits for the one
// its client lost, once the client listens. False when the stream ended first:
// the next one does it.
func (ps *WorkspaceServer) takeOverLost(stream context.Context, sessID string) bool {
	if len(ps.replaces(sessID)) == 0 {
		return true
	}
	select {
	case <-time.After(restartSettle):
	case <-stream.Done():
		return false
	case <-ps.done:
		return false
	}
	for _, from := range ps.replaces(sessID) {
		ps.goneMu.Lock()
		if g := ps.gone[from]; g != nil {
			g.moved = true
		}
		ps.goneMu.Unlock()
		ps.moveSessionState(from, sessID)
	}
	return true
}

// moveSessionState has a session take over another's task, the tasks it was
// given, its open requests and the answers it may have missed.
func (ps *WorkspaceServer) moveSessionState(from, to string) {
	ps.sessionTasksMu.Lock()
	if on, ok := ps.sessionTasks[from]; ok {
		if _, has := ps.sessionTasks[to]; !has {
			ps.sessionTasks[to] = on
		}
		delete(ps.sessionTasks, from)
	}
	ps.sessionTasksMu.Unlock()
	ps.noteHands(func(n *handNotes) {
		for i := range n.given {
			if n.given[i].sessID == from {
				n.given[i].sessID = to
			}
		}
	})
	// An id asked again since is another command's: it must not get the answer.
	again := map[string]bool{}
	ps.callsMu.Lock()
	for _, call := range ps.calls {
		again[call.p.RequestID] = again[call.p.RequestID] || call.session == to
	}
	for _, call := range ps.calls {
		// Not as another asking: one under way here still goes on.
		if call.session == from && !again[call.p.RequestID] {
			call.session = to
		}
	}
	ps.callsMu.Unlock()
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	for _, v := range ps.unheard {
		if v.sessID == from && !again[v.requestID] {
			v.sessID = to
		}
	}
}

// sessionNow is the session that the client of sessID is on by now: what it
// sent on the one it lost may arrive after it started the next.
func (ps *WorkspaceServer) sessionNow(sessID string) string {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	for g := ps.gone[sessID]; g != nil && g.moved; g = ps.gone[sessID] {
		sessID = g.next
	}
	return sessID
}
