// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"crypto/rand"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	zlog "github.com/rs/zerolog/log"
)

const errTooManyConnections err = "too many agent connections"

// Hub is the set of logical connections this process holds. Maps keyed by
// id, workspace and user give O(1) admission, lookup and removal; a
// connection is counted from admission until its End, including its grace
// window.
type Hub struct {
	closing   chan struct{} // closed by CloseAll
	closeOnce sync.Once
	mu        sync.Mutex
	byID      map[string]*connection
	perWS     map[int64]int
	perUser   map[string]int
	releases  map[string]uint64      // CloseAccount calls so far, by account
	ending    map[string]*connection // over, their engines still writing; for supersede
}

func NewHub() *Hub {
	return &Hub{closing: make(chan struct{}), byID: map[string]*connection{}, perWS: map[int64]int{}, perUser: map[string]int{}, releases: map[string]uint64{}, ending: map[string]*connection{}}
}

// admit creates and registers a connection, or refuses past the limits. The
// check and the registration share one lock so two upgrades cannot both pass.
// token is the bearer token the bridge presented, which the engine hands on to
// the agent for the workspace's MCP server.
func (h *Hub) admit(workspaceID int64, userID, token string, meta bridgeMeta) (*connection, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.perWS[workspaceID] >= maxConnsPerWS || h.perUser[userID] >= maxConnsPerUser {
		return nil, errTooManyConnections
	}
	return h.registerLocked(workspaceID, userID, token, meta), nil
}

// replace swaps a connection that could not be resumed for a fresh one in the
// same place. The resume was let in past the limits, so its replacement is.
func (h *Hub) replace(old *connection, token string, meta bridgeMeta) *connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(old)
	c := h.registerLocked(old.workspaceID, old.userID, token, meta)
	c.replaced = old
	return c
}

// supersede ends the connection the bridge of c had before, still held here in
// its grace window or just replaced, and returns once its engine has torn down
// or after releaseWait: what it still had to write is then written.
func (h *Hub) supersede(c *connection, id string) {
	old := c.replaced
	if old == nil {
		held, ok := h.lookup(id, c.workspaceID, c.userID, c.meta.member)
		if !ok {
			held, ok = h.stillEnding(id, c.workspaceID, c.userID, c.meta.member)
		}
		if !ok || held == c {
			return
		}
		old = held
		old.End(errReplaced)
	}
	waitStopped([]*connection{old})
}

// waitStopped waits, up to releaseWait, until the connections' engines have
// torn down, and reports whether they all have.
func waitStopped(conns []*connection) bool {
	timeout := time.After(releaseWait)
	for _, c := range conns {
		if stopped := c.engineStopped(); stopped != nil {
			select {
			case <-stopped:
			case <-timeout:
				return false
			}
		}
	}
	return true
}

func (h *Hub) registerLocked(workspaceID int64, userID, token string, meta bridgeMeta) *connection {
	c := newConnection(rand.Text(), workspaceID, userID, meta)
	c.token = token
	c.hubClosing = h.closing
	c.hub = h
	h.byID[c.id] = c
	h.perWS[workspaceID]++
	h.perUser[userID]++
	go func() {
		<-c.Done()
		h.mu.Lock()
		h.ending[c.id] = c
		h.removeLocked(c)
		h.mu.Unlock()
		if stopped := c.engineStopped(); stopped != nil {
			<-stopped
		}
		h.mu.Lock()
		delete(h.ending, c.id)
		h.mu.Unlock()
	}()
	return c
}

// lookup finds a connection to resume. Another workspace's, user's or member's
// id is treated as unknown, never as an error that would confirm it exists.
// Resuming sends again what the connection was sent, its own token among it,
// and a card names its id to whoever reads the task.
func (h *Hub) lookup(id string, workspaceID int64, userID, member string) (*connection, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.byID[id]
	if !ok || c.workspaceID != workspaceID || c.userID != userID || c.meta.member != member {
		return nil, false
	}
	return c, true
}

// others are the workspace's connections besides c.
func (h *Hub) others(c *connection) []*connection {
	h.mu.Lock()
	defer h.mu.Unlock()
	var cs []*connection
	for _, o := range h.byID {
		if o != c && o.workspaceID == c.workspaceID && o.userID == c.userID {
			cs = append(cs, o)
		}
	}
	return cs
}

// stillEnding finds, as lookup does, a connection that is over while its engine
// may still be writing the end of its turn.
func (h *Hub) stillEnding(id string, workspaceID int64, userID, member string) (*connection, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.ending[id]
	return c, ok && c.workspaceID == workspaceID && c.userID == userID && c.meta.member == member
}

// removeLocked forgets c, once: replace may have done so already.
func (h *Hub) removeLocked(c *connection) {
	if h.byID[c.id] != c {
		return
	}
	delete(h.byID, c.id)
	if h.perWS[c.workspaceID]--; h.perWS[c.workspaceID] <= 0 {
		delete(h.perWS, c.workspaceID)
	}
	if h.perUser[c.userID]--; h.perUser[c.userID] <= 0 {
		delete(h.perUser, c.userID)
	}
}

// Accounts are the user ids with a connection here.
func (h *Hub) Accounts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.perUser))
	for userID := range h.perUser {
		out = append(out, userID)
	}
	return out
}

// CloseAll tells every bridge the server is going away, then ends each
// connection, and returns as CloseAccount does: a turn's next server reads
// what this one wrote of it. Called from App.Shutdown.
func (h *Hub) CloseAll(reason string) {
	h.closeOnce.Do(func() { close(h.closing) })
	h.mu.Lock()
	all := make([]*connection, 0, len(h.byID))
	for _, c := range h.byID {
		all = append(all, c)
	}
	h.mu.Unlock()
	for _, c := range all {
		c.Control(control{Kind: "error", Error: "server_shutdown", Message: reason})
		c.endWith(websocket.CloseGoingAway, reason, fmt.Errorf("%w: %s", errServerShutdown, reason))
	}
	if !waitStopped(all) {
		zlog.Warn().Msg("acp v1: not every link tore down in time before the shutdown")
	}
}

// CloseAccount ends one account's connections as CloseAll ends them all, for
// an account moved to another instance, and returns how many it ended. The
// bridge is told the server is going away, the one word it reconnects on,
// and reaches the account's new owner. The hub stays open.
//
// It returns once each connection's engine has torn down, or after
// releaseWait: what a teardown says, the agent gone and its permission cards
// closed, is then said while the account is still this instance's, not after
// its new owner has taken the agent up.
func (h *Hub) CloseAccount(userID, reason string) int {
	h.mu.Lock()
	h.releases[userID]++
	var account []*connection
	for _, c := range h.byID {
		if c.userID == userID {
			account = append(account, c)
		}
	}
	h.mu.Unlock()
	for _, c := range account {
		c.Control(control{Kind: "error", Error: "server_shutdown", Message: reason})
		c.endWith(websocket.CloseGoingAway, reason, fmt.Errorf("%w: %s", errAccountReleased, reason))
	}
	if !waitStopped(account) {
		zlog.Warn().Str("user_id", userID).Msg("acp v1: a released account's links did not tear down in time")
	}
	return len(account)
}

// GatewayEnded is told by an agent's machine that its gateway has ended. One
// that was killed said no goodbye, and its link would hold the agent's tasks
// for the whole grace window, from the agent started again meanwhile.
func (h *Hub) GatewayEnded(userID string, workspaceID int64, agent string) {
	h.mu.Lock()
	var gone []*connection
	for _, c := range h.byID {
		// A custom agent's gateway names none.
		if c.userID == userID && c.workspaceID == workspaceID && (c.meta.Agent == "" || c.meta.Agent == agent) {
			gone = append(gone, c)
		}
	}
	h.mu.Unlock()
	bridge := &goneBridge{until: time.Now().Add(goneWait)}
	for _, c := range gone {
		if c.detached() {
			c.bridgeGone(bridge)
		}
	}
	for _, c := range gone {
		c.bridgeGone(bridge)
	}
}

// releasesOf counts the releases of userID's account so far.
func (h *Hub) releasesOf(userID string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.releases[userID]
}
