// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	"github.com/mustafaturan/monoflake"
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

// reopenWithin is how long a permission request on a session not held waits for
// its client to reopen it: after a restart the request may come first, and a
// session carried on leaves no doubt whose it is. A test may shorten it.
var reopenWithin = 3 * time.Second

// lostID is a session, and the agentKey of a request told that it is no more:
// anybody of the account can name a session in a request.
type lostID struct{ session, key string }

// goneSession is a session whose client was told 404.
type goneSession struct {
	client string
	at     time.Time
	next   string // the session it started instead, "" until it has
	unsure bool   // which one that is, or it may have started too late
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
	id := lostID{sessID, agentKey(ctx)}
	if id.key == "" {
		return
	}
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	maps.DeleteFunc(ps.gone, func(_ lostID, g *goneSession) bool { return time.Since(g.at) > reconnectGrace })
	if g := ps.gone[id]; g != nil {
		if g.next == "" && !g.unsure {
			g.at = time.Now() // its client did not start over the last time
		}
		return
	}
	if ps.gone == nil {
		ps.gone = map[lostID]*goneSession{}
	}
	ps.gone[id] = &goneSession{client: info.ClientName, at: time.Now()}
}

// sessionBack forgets that a session was lost: its client reopened it. Should
// that client start a new one all the same, what it asked stays where it is.
func (ps *WorkspaceServer) sessionBack(sessID string) {
	ps.goneMu.Lock()
	defer ps.goneMu.Unlock()
	maps.DeleteFunc(ps.gone, func(id lostID, _ *goneSession) bool { return id.session == sessID })
}

// Reopened reports whether a session is held here, once its client had the time
// to reopen it.
func (ps *WorkspaceServer) Reopened(ctx context.Context, sessID string) bool {
	if ps.Connected(sessID) {
		return true
	}
	if ps.tokenSvc == nil {
		return false
	}
	if _, err := ps.tokenSvc.ValidateMCPSessionToken(ctx, sessID, ps.userID, monoflake.ID(ps.workspaceID).String()); err != nil {
		return false // no session of this server's, so nobody reopens it
	}
	late := time.After(reopenWithin)
	again := time.NewTicker(50 * time.Millisecond)
	defer again.Stop()
	for !ps.Connected(sessID) {
		select {
		case <-again.C:
		case <-late:
			return false
		case <-ctx.Done():
			return false
		case <-ps.done:
			return false
		}
	}
	return true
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
		if id.key != key || g.client != client.Name || g.moved {
			continue
		}
		switch {
		case time.Since(g.at) > restartWithin:
			g.unsure = g.unsure || g.next == ""
		case g.next == "":
			lost = append(lost, id.session)
		case ps.gone[lostID{g.next, key}] == nil:
			g.unsure = true // two started, and either may be its client's
		}
	}
	for id, g := range ps.gone {
		// One lost again before it took anything over passes that on.
		if id.key == key && !g.moved && (slices.Contains(lost, id.session) || g.next != "" && slices.Contains(lost, g.next)) {
			g.next, g.unsure = sessID, g.unsure || len(lost) > 1
		}
	}
}

// replaces lists the lost sessions whose waiting requests a session is yet to
// take over, and how long it has to wait for that.
func (ps *WorkspaceServer) replaces(sessID string) (lost []lostID, wait time.Duration) {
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
	for _, id := range lost {
		if ps.Connected(id.session) {
			ps.sessionBack(id.session) // as it was told that it is gone
		}
	}
	ps.goneMu.Lock()
	lost = slices.DeleteFunc(lost, func(id lostID) bool { return ps.gone[id] == nil })
	for _, id := range lost {
		ps.gone[id].moved = true // before the move, see fileCall
	}
	ps.goneMu.Unlock()
	ps.moveRequests(lost, sessID)
	return true
}

// moveRequests has a session wait for what was asked on lost ones, and for the
// answers those may have missed, each with the token it was asked with. The
// tasks they were on stay behind: the new session's own commands are not judged
// by them, and what moves still is.
func (ps *WorkspaceServer) moveRequests(lost []lostID, to string) {
	on := map[string]int64{}
	for _, id := range lost {
		on[id.session], _ = ps.mappedTask(id.session)
	}
	ps.confirmingMu.Lock()
	defer ps.confirmingMu.Unlock()
	ps.callsMu.Lock()
	defer ps.callsMu.Unlock()
	// Two commands asked under one id stay where they are: the answer to one
	// would allow the other.
	asked := map[string]*permissionCall{}
	twice := map[string]bool{}
	note := func(session string, call *permissionCall) {
		if _, left := on[session]; !left && session != to {
			return
		}
		id := call.p.RequestID
		twice[id] = twice[id] || asked[id] != nil && asked[id] != call
		asked[id] = call
	}
	for _, call := range ps.calls {
		note(call.session, call)
	}
	for _, v := range ps.unheard {
		if v.call != nil {
			note(v.sessID, v.call)
		}
	}
	moves := func(session string, call *permissionCall) bool {
		return slices.Contains(lost, lostID{session, call.key}) && !twice[call.p.RequestID]
	}
	for _, call := range ps.calls {
		// Not as another asking: one under way here still goes on.
		if moves(call.session, call) {
			call.wasOn = append(call.wasOn, on[call.session])
			call.session, call.replacedAt = to, 0 // nothing else is asked there under its id
		}
	}
	for _, v := range ps.unheard {
		if v.call != nil && moves(v.sessID, v.call) {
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
	for g := ps.gone[lostID{sessID, key}]; g != nil && g.moved; g = ps.gone[lostID{sessID, key}] {
		sessID = g.next
	}
	return sessID
}
