// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusteraccounts

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/ownedaccounts"
	"github.com/mustafaturan/monoflake"
)

// held is what a fake hub or manager holds: links or servers by account.
type held struct {
	mu      sync.Mutex
	by      map[string]int
	reasons []string
}

func newHeld(by map[string]int) *held { return &held{by: by} }

func (h *held) Accounts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for userID := range h.by {
		out = append(out, userID)
	}
	slices.Sort(out)
	return out
}

func (h *held) CloseAccount(userID, reason string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reasons = append(h.reasons, reason)
	n := h.by[userID]
	delete(h.by, userID)
	return n
}

func (h *held) RemoveAccount(userID string) int { return h.CloseAccount(userID, "") }

func (h *held) size() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.by)
}

type releases struct{ links, servers, count int }

func (r *releases) Released(links, servers int) {
	r.count++
	r.links += links
	r.servers += servers
}

type world struct {
	acp, mcp *held
	owned    ownedaccounts.Controller
	forgot   []int64
	metrics  *releases
	c        *controller
}

func newWorld(acp, mcp map[string]int) *world {
	w := &world{acp: newHeld(acp), mcp: newHeld(mcp), owned: ownedaccounts.New(nil), metrics: &releases{}}
	w.c = New(Params{ACP: w.acp, MCP: w.mcp, Owned: w.owned, Forget: func(a int64) { w.forgot = append(w.forgot, a) }, Metrics: w.metrics}).(*controller)
	return w
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const account int64 = 482467435371298817

var userID = monoflake.ID(account).String()

// A release ends the account's links and servers and nobody else's, takes
// it out of the owned set, forgets it, and counts what it ended.
func TestAReleaseLetsGoOfTheAccountOnly(t *testing.T) {
	w := newWorld(map[string]int{userID: 2, "other": 1}, map[string]int{userID: 3})
	w.owned.Record(account)
	w.owned.Record(7)
	links, servers := w.c.Release(context.Background(), account)
	if links != 2 || servers != 3 {
		t.Fatalf("ended %d links, %d servers", links, servers)
	}
	if w.owned.Owns(account) || !w.owned.Owns(7) {
		t.Error("the owned set is wrong after the release")
	}
	if !slices.Equal(w.forgot, []int64{account}) {
		t.Errorf("forgot %v", w.forgot)
	}
	if *w.metrics != (releases{links: 2, servers: 3, count: 1}) {
		t.Errorf("counted %+v", *w.metrics)
	}
	if w.acp.size() != 1 || !slices.Equal(w.acp.reasons, []string{"the account moved to another instance"}) {
		t.Errorf("links left %d, reasons %q", w.acp.size(), w.acp.reasons)
	}
}

// A claim lets go as a release does, but leaves the owned set and the
// notifier to the notifier, which already dropped the account.
func TestAClaimLetsGoOfWhatIsHeld(t *testing.T) {
	w := newWorld(map[string]int{userID: 1}, map[string]int{userID: 1})
	w.owned.Record(account)
	w.c.ClaimedAway(account)
	if w.acp.size()+w.mcp.size() != 0 {
		t.Error("the claimed account's links or servers are still held")
	}
	if !w.owned.Owns(account) || len(w.forgot) != 0 || w.metrics.count != 0 {
		t.Error("a claim touched the owned set, the notifier or the release count")
	}
}

// A fence lets go of every account's links and servers here, whether or
// not the owned set named the account, and a sweep already running is not
// started twice.
func TestAFenceSweepsEverythingHeld(t *testing.T) {
	w := newWorld(map[string]int{"u1": 1, "u2": 1}, map[string]int{"u2": 1, "u3": 1})
	// An account owned: the fence forgets it, as a release does, so
	// recorded again it waits for a fence of its own.
	w.owned.Record(42)
	w.c.sweeping.Store(true)
	w.c.Fence()
	if w.mcp.size() != 2 || !w.c.Fenced() {
		t.Fatal("a second sweep started while one runs")
	}
	if w.owned.Owns(42) || !slices.Equal(w.forgot, []int64{42}) {
		t.Errorf("a fenced account is still owned, or not forgotten: %v", w.forgot)
	}
	if w.owned.Record(43); w.owned.Owns(43) {
		t.Error("fenced, the owned set records an account")
	}
	w.c.sweeping.Store(false)
	w.c.Fence()
	waitFor(t, "the sweep", func() bool { return w.acp.size()+w.mcp.size() == 0 && !w.c.sweeping.Load() })
	if !slices.Equal(w.acp.reasons, []string{"this instance left the cluster", "this instance left the cluster", "this instance left the cluster"}) {
		t.Errorf("links ended for %q", w.acp.reasons)
	}
	w.c.Unfence()
	if w.c.Fenced() {
		t.Error("still fenced")
	}
	if w.owned.Record(43); !w.owned.Owns(43) {
		t.Error("unfenced, the owned set records nothing")
	}
}

// Swept returns once the fence's sweep has let go of everything, which is
// what a shutdown waits for before it closes the agents' streams.
func TestSweptWaitsForTheSweep(t *testing.T) {
	ctx := context.Background()
	w := newWorld(map[string]int{"u1": 1}, map[string]int{"u1": 1})
	w.c.Swept(ctx) // none yet
	w.acp.mu.Lock()
	w.c.Fence()
	over, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	w.c.Swept(over)
	if over.Err() == nil {
		t.Error("swept while the sweep was held up")
	}
	w.acp.mu.Unlock()
	w.c.Swept(ctx)
	if w.acp.size()+w.mcp.size() != 0 {
		t.Error("swept with something still held")
	}
}

// Each account joining is checked in the background and counted under its
// result.
func TestGitSyncOnJoinCountsEachResult(t *testing.T) {
	type result struct {
		queued bool
		err    error
	}
	results := map[int64]result{1: {true, nil}, 2: {false, nil}, 3: {false, errDown}}
	var (
		mu  sync.Mutex
		got = map[string]int{}
	)
	join := GitSyncOnJoin(context.Background(), func(_ context.Context, account int64) (bool, error) {
		r := results[account]
		return r.queued, r.err
	}, func(r string) {
		mu.Lock()
		defer mu.Unlock()
		got[r]++
	})
	for account := range results {
		join(account)
	}
	waitFor(t, "every result", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return got[GitSyncQueued] == 1 && got[GitSyncClean] == 1 && got[GitSyncError] == 1
	})
}

type testErr string

func (e testErr) Error() string { return string(e) }

const errDown testErr = "db down"
