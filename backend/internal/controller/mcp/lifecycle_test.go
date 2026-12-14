// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"runtime"
	"testing"
	"time"
)

// Manager.Remove must Close the server so its background goroutines stop, rather than
// just dropping the map entry and leaking them.
func TestManagerRemoveClosesServer(t *testing.T) {
	ws := &WorkspaceServer{done: make(chan struct{})}
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer { return ws })

	m.Get(1, "user")
	m.Remove(1)

	select {
	case <-ws.done:
		// closed as expected
	default:
		t.Fatal("Remove did not Close the server (done channel not closed)")
	}

	ws.Close() // idempotent: must not panic on a second close
}

// Close must actually stop the StartPing ticker goroutine (previously it ran forever).
func TestStartPingStopsOnClose(t *testing.T) {
	ws := &WorkspaceServer{done: make(chan struct{})}

	before := runtime.NumGoroutine()
	ws.StartPing() // launches one ticker goroutine (60s tick; it will not fire in this test)
	ws.Close()     // should cause the goroutine to return via <-ps.done

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before {
		t.Fatalf("StartPing goroutine did not exit after Close (before=%d, now=%d)", before, runtime.NumGoroutine())
	}
}

// RemoveAccount tears down the servers of the workspaces one account owns,
// stopping their goroutines, and leaves every other account's alone.
func TestManagerRemoveAccountClosesOnlyThatAccountsServers(t *testing.T) {
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		if workspaceID == 4 {
			return nil
		}
		srv := &WorkspaceServer{workspaceID: workspaceID, userID: userID, done: make(chan struct{})}
		srv.StartPing()
		srv.StartPoller(nil) // 60 s ticks: it never polls in this test
		return srv
	})
	before := runtime.NumGoroutine()
	first, second, other := m.Get(1, "acct-a"), m.Get(2, "acct-a"), m.Get(3, "acct-b")
	m.Get(4, "acct-a") // a server that could not be made
	t.Cleanup(func() { m.RemoveAccount("acct-a"); m.RemoveAccount("acct-b") })

	if n := m.RemoveAccount("acct-a"); n != 2 {
		t.Fatalf("removed %d servers, want 2", n)
	}
	// Each server ran a ping and a poll goroutine: the released account's
	// four stop, and the other account's two go on.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if now := runtime.NumGoroutine(); now > before+2 {
		t.Fatalf("the released account's ping and poll goroutines leaked (before=%d, now=%d, want %d)", before, now, before+2)
	}
	for _, srv := range []*WorkspaceServer{first, second} {
		select {
		case <-srv.done:
		default:
			t.Fatalf("workspace %d's server was not closed", srv.workspaceID)
		}
	}
	select {
	case <-other.done:
		t.Fatal("another account's server was closed")
	default:
	}
	if m.Get(3, "acct-b") != other {
		t.Error("another account's server was removed")
	}
	if m.Get(1, "acct-a") == first {
		t.Error("a removed server is still served")
	}
	if n := m.RemoveAccount("acct-c"); n != 0 {
		t.Errorf("an account holding nothing removed %d", n)
	}
}
