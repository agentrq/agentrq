// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// A client told 404 starts a new session: it is still the same agent, which
// waits for the answers to what it asked before and never asks again. Nothing it
// sends says so, so the new session takes over only what was asked with its own
// token, and only as the one session that token started at the time. Where that
// leaves a doubt, everything stays where it is.

// restartWithin is how soon after the 404 the new session starts. Nothing is
// taken over sooner, as another may still start. A test may shorten it.
var restartWithin = 5 * time.Second

// restartSettle is the least time a session that replaces a lost one is told
// nothing: Claude Code opens its push stream before it listens for answers, and
// drops one that comes in between. A test may shorten it.
var restartSettle = 2 * time.Second

// goneSession is a session whose client was told 404.
type goneSession struct {
	key    string // agentKey of the request told so
	client string
	at     time.Time
	next   string // the session it started instead, "" until it has
	unsure bool   // which one that is
	moved  bool   // what waited for it is next's by now
}

// agentKey tells the tokens of two agents apart, "" where there is none: one
// made for another person or at another time is another's. One token used twice
// reads the same.
func agentKey(ctx context.Context) string {
	claims, _ := ctx.Value(auth.CtxKeyMCPClaims).(*auth.Claims)
	if claims == nil || claims.ExpiresAt == nil {
		return ""
	}
	return fmt.Sprintf("%q %q %d %t %d", claims.Subject, claims.Member, claims.Number, claims.ByHand, claims.ExpiresAt.Unix())
}

// sessionGone notes that a session's client was told that it is no more.
func (ps *WorkspaceServer) sessionGone(ctx context.Context, sessID string, info mcp.SessionInfo) {
	key := agentKey(ctx)
	if key == "" {
		return
	}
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
	ps.gone[sessID] = &goneSession{key: key, client: info.ClientName, at: time.Now()}
}

// sessionBack forgets that a session was lost: its client reopened it.
func (ps *WorkspaceServer) sessionBack(sessID string) {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	delete(ps.gone, sessID)
}

// sessionStarted notes which lost session a new one replaces.
func (ps *WorkspaceServer) sessionStarted(ctx context.Context, sessID string, client *agentlink.ClientInfo) {
	key := agentKey(ctx)
	if client == nil || key == "" {
		return
	}
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	var lost []string
	for id, g := range ps.gone {
		if g.key != key || g.client != client.Name || time.Since(g.at) > restartWithin || g.moved {
			continue
		}
		switch {
		case g.next == "":
			lost = append(lost, id)
		case ps.gone[g.next] == nil:
			g.unsure = true // two started, and either may be its client's
		}
	}
	for _, id := range lost {
		ps.gone[id].next, ps.gone[id].unsure = sessID, len(lost) > 1
		for _, g := range ps.gone {
			// One lost again before it took anything over passes that on.
			if g.next == id && !g.moved {
				g.next, g.unsure = sessID, g.unsure || len(lost) > 1
			}
		}
	}
}

// replaces lists the lost sessions whose waiting requests a session is yet to
// take over, and how long it has to wait for that.
func (ps *WorkspaceServer) replaces(sessID string) (lost []string, wait time.Duration) {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	for id, g := range ps.gone {
		if g.next == sessID && !g.moved && !g.unsure {
			lost = append(lost, id)
			wait = max(wait, restartSettle, time.Until(g.at.Add(restartWithin)))
		}
	}
	return lost, wait
}

// takeOverLost gives a session whose push stream opened what waits for the one
// its client lost. False when the stream ended first: the next one does it.
func (ps *WorkspaceServer) takeOverLost(stream context.Context, sessID string) bool {
	lost, wait := ps.replaces(sessID)
	if len(lost) == 0 {
		return true
	}
	select {
	case <-time.After(wait):
	case <-stream.Done():
		return false
	case <-ps.done:
		return false
	}
	lost, _ = ps.replaces(sessID)
	for _, from := range lost {
		if ps.Connected(from) {
			ps.sessionBack(from) // as it was told that it is gone
			continue
		}
		key := ""
		ps.goneMu.Lock()
		if g := ps.gone[from]; g != nil {
			g.moved, key = true, g.key
		}
		ps.goneMu.Unlock()
		ps.moveRequests(from, sessID, key)
	}
	return true
}

// moveRequests has a session wait for what another asked with the token key, and
// for the answers that one may have missed. What was asked with another token
// stays, as anybody of the account can name a session in a request. So do the
// tasks the other was on: the new session's own commands are not judged by them.
func (ps *WorkspaceServer) moveRequests(from, to, key string) {
	if key == "" {
		return
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	// An id asked again since is another command's: it must not get the answer.
	again := map[string]bool{}
	for _, call := range ps.calls {
		again[call.p.RequestID] = again[call.p.RequestID] || call.session == to
	}
	for _, call := range ps.calls {
		// Not as another asking: one under way here still goes on.
		if call.session == from && call.key == key && !again[call.p.RequestID] {
			call.session = to
		}
	}
	for _, v := range ps.unheard {
		if v.sessID == from && v.call != nil && v.call.key == key && !again[v.requestID] {
			v.sessID = to
		}
	}
}

// sessionNow is the session that the client of sessID is on by now: what it
// sent on the one it lost may arrive after it started the next.
func (ps *WorkspaceServer) sessionNow(ctx context.Context, sessID string) string {
	key := agentKey(ctx)
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	for g := ps.gone[sessID]; g != nil && g.moved && g.key == key; g = ps.gone[sessID] {
		sessID = g.next
	}
	return sessID
}
