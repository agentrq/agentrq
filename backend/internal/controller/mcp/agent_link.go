// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

// AttachAgentLink adds a native agent connection to the workspace. Attaching
// the same link twice is a no-op.
func (ps *WorkspaceServer) AttachAgentLink(link agentlink.Link) {
	ps.linksMu.Lock()
	if slices.ContainsFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == link.ID() }) {
		ps.linksMu.Unlock()
		return
	}
	ps.links = append(ps.links, link)
	ps.linksMu.Unlock()
	ps.refreshConnected()
	// By then the link has queued a cut turn it carries on, with its messages.
	ps.HandOverSoon()
}

// DetachAgentLink removes a link and tells the open pages that what it
// reported no longer holds.
func (ps *WorkspaceServer) DetachAgentLink(ctx context.Context, id string) {
	ps.linksMu.Lock()
	i := slices.IndexFunc(ps.links, func(l agentlink.Link) bool { return l.ID() == id })
	if i >= 0 {
		ps.links = slices.Delete(ps.links, i, i+1)
		delete(ps.linkWork, id)
	}
	ps.linksMu.Unlock()
	if i < 0 {
		return
	}
	// Deferred, so a panic below, as a refused id makes, cannot leave a gone
	// agent shown as connected.
	defer ps.refreshConnected()
	ps.leaveUnheard(context.WithoutCancel(ctx), id)
	ps.agentSessionEnded(context.WithoutCancel(ctx), id)
}

// agentLinks is a copy of the attached links, in attach order, so a link's
// methods are never called with linksMu held. A slice and a linear scan are
// deliberate: a workspace has a handful of links at most, where a map costs
// more than it saves and loses the order the live-session readers depend on.
func (ps *WorkspaceServer) agentLinks() []agentlink.Link {
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	return slices.Clone(ps.links)
}

func (ps *WorkspaceServer) agentLink(id string) (agentlink.Link, bool) {
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	for _, l := range ps.links {
		if l.ID() == id {
			return l, true
		}
	}
	return nil, false
}

func (ps *WorkspaceServer) linkIDs() []string {
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	ids := make([]string, 0, len(ps.links))
	for _, l := range ps.links {
		ids = append(ids, l.ID())
	}
	return ids
}

func (ps *WorkspaceServer) hasAgentLinks() bool {
	ps.linksMu.RLock()
	defer ps.linksMu.RUnlock()
	return len(ps.links) > 0
}

// pickLinkFor chooses the one link a task goes to, among those running the
// agent it names (agentID, 0 for any): the link already holding the task's
// session, else an idle one (the first when several are), else the first
// link, else nil. MCP sessions are not chosen between — they are broadcast
// to, as they always were.
func (ps *WorkspaceServer) pickLinkFor(taskID, agentID int64) agentlink.Link {
	var best agentlink.Link
	bestFree := -1
	for _, l := range ps.agentLinks() {
		if !ps.runsAgent(ps.reportedAgent(l.ID()), agentID) {
			continue
		}
		owns, free := l.Dispatch(taskID)
		if owns {
			return l
		}
		if free > bestFree {
			best, bestFree = l, free
		}
	}
	return best
}

// linkHolding is the attached link with a turn for the task queued or
// running, if any.
func (ps *WorkspaceServer) linkHolding(taskID int64) (agentlink.Link, bool) {
	links := ps.agentLinks()
	if i := slices.IndexFunc(links, func(l agentlink.Link) bool { return l.Holds(taskID) }); i >= 0 {
		return links[i], true
	}
	return nil, false
}

// RunsTask reports whether a native agent attached here is in the middle of a
// turn of the task.
func (ps *WorkspaceServer) RunsTask(taskID int64) bool {
	l, held := ps.linkHolding(taskID)
	if !held {
		return false
	}
	r, ok := l.(interface{ Runs(taskID int64) bool })
	return !ok || r.Runs(taskID)
}

// MachineSessionOf is the machine session agentrqd started the attached agent
// of this name as, 0 when that is not known. An agent added by its own command
// reports its program, where its session has the id it was added under.
func (ps *WorkspaceServer) MachineSessionOf(agent string) int64 {
	for _, l := range ps.agentLinks() {
		info := ps.reportedAgent(l.ID())
		if info == nil || info.Agent != agent && info.Name != agent {
			continue
		}
		if s, ok := l.(interface{ MachineSession() int64 }); ok && s.MachineSession() != 0 {
			return s.MachineSession()
		}
	}
	return 0
}

// refreshConnected publishes agent.connected when the combined answer — any
// MCP stream, or any link — changes, and only then. Holding connectedMu while
// recomputing is what keeps a stream ending and a link attaching at the same
// moment from publishing their answers in the wrong order. Lock order is
// always connectedMu, then linksMu.
//
// Every call is an agent arriving or leaving, so the agents list goes out each
// time, after the lock: an agent of one kind leaving beside another changes it
// without changing the answer.
func (ps *WorkspaceServer) refreshConnected() {
	ps.refreshConnectedFlag()
	ps.publishAgents()
}

func (ps *WorkspaceServer) refreshConnectedFlag() {
	ps.connectedMu.Lock()
	defer ps.connectedMu.Unlock()
	now := ps.IsAgentConnected()
	if now == ps.connected {
		return
	}
	ps.connected = now
	ps.publishAgentConnected(now)
}
