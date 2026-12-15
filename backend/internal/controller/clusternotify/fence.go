// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	zlog "github.com/rs/zerolog/log"
)

// fenceWait is the fences this instance sent itself for an account since
// it joined it, any of which admits it, and when it sent the last.
type fenceWait struct {
	ids map[string]struct{}
	at  time.Time
}

// admit reports whether a notice for account, owned here, may be applied:
// only one committed after this instance joined the account. The previous
// owner applied those committed before it let go, so applying them here too
// would apply them twice. A listener receives notices in the order they were
// committed, so on joining (Join), or the first time an account is met
// after it, this instance sends itself a fence and drops the account's
// notices until the fence comes back: every one after it was committed after
// the join. Losing the few in between is acceptable; applying one twice is
// not.
func (c *controller) admit(account int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.admitted[account]; ok {
		return true
	}
	// Under mu: a release forgets the account under mu after it left the
	// owned set, so a fence is only ever sent while the account is owned.
	if !c.owned.Owns(account) {
		return false
	}
	if w := c.fencing[account]; w == nil || time.Since(w.at) >= c.t.FenceRetry {
		c.sendFence(account)
	}
	return false
}

// Join sends the fence early, so it is usually back before the account's
// first notice.
func (c *controller) Join(account int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.admitted[account]; ok || c.fencing[account] != nil || !c.owned.Owns(account) {
		return
	}
	c.sendFence(account)
}

// sendFence queues a fence for account, and adds it to those admit waits
// for. Under mu.
func (c *controller) sendFence(account int64) {
	w := c.fencing[account]
	if w == nil {
		w = &fenceWait{ids: map[string]struct{}{}}
		c.fencing[account] = w
	}
	w.ids[c.enqueue(entity.ClusterNotice{Account: account, Kind: entity.ClusterNoticeFence})] = struct{}{}
	w.at = time.Now()
}

// awaits is whether admit still waits for fence n: one queued before the
// account was admitted, released or claimed is never sent, as another
// instance would take it for a claim by an instance that let go.
func (c *controller) awaits(n entity.ClusterNotice) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.fencing[n.Account]
	if w == nil {
		return false
	}
	_, ok := w.ids[n.ID]
	return ok
}

// fenced admits the account a fence came back for, if it is one sent since
// the account last joined and the account is still owned here. Another
// instance's fence is a claim: see claimedAway.
func (c *controller) fenced(n entity.ClusterNotice) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n.Origin != c.origin {
		c.claimedAway(n)
		return
	}
	w := c.fencing[n.Account]
	if w == nil {
		return
	}
	if _, ok := w.ids[n.ID]; !ok {
		return
	}
	delete(c.fencing, n.Account)
	if c.owned.Owns(n.Account) {
		c.admitted[n.Account] = struct{}{}
		c.metrics.Notice(n.Kind, Applied)
	}
}

// claimedAway lets go of an account another instance fenced after this one
// was admitted to it: that instance joined the account later, so the cluster
// proxy sends it there now, and the proxy may skip a release. A retried
// fence counts too, though its sender may be the older holder whose own
// fence was lost: that costs one move, undone by the next request here,
// where ignoring it would leave both applying the account's notices. Only an
// admitted account: a fence received before this instance's own came back
// may have been committed before this instance joined. The account leaves
// the owned set here, in the listener, before the next notice: those
// committed before the claim were applied here, as the claimer drops them
// behind its fence, and those after it are the claimer's alone. What this
// instance holds for it goes after, as on a release. Under mu.
func (c *controller) claimedAway(n entity.ClusterNotice) {
	if _, ok := c.admitted[n.Account]; !ok || !c.owned.Owns(n.Account) {
		return
	}
	c.owned.Release(n.Account)
	delete(c.admitted, n.Account)
	delete(c.fencing, n.Account)
	c.metrics.ClaimedAway()
	zlog.Debug().Int64("account", n.Account).Str("by", n.Origin).Msg("[cluster] another instance claimed an account")
	go c.letGo(n.Account)
}

// letGo lets go of what this instance holds for an account claimed away,
// unless it joined the account again since: what it holds then is the new
// join's.
func (c *controller) letGo(account int64) {
	if !c.owned.Owns(account) {
		c.claimed(account)
	}
}

func (c *controller) Forget(account int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.admitted, account)
	delete(c.fencing, account)
}
