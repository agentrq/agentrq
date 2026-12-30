// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func (h *Hub) count() (all, inWS100, forUser1 int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.byID), h.perWS[100], h.perUser["user-1"]
}

func (h *Hub) read(do func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	do()
}

func TestHub(t *testing.T) {
	t.Run("the fifth connection to one workspace is refused", func(t *testing.T) {
		h := NewHub()
		for i := range maxConnsPerWS {
			if _, err := h.admit(100, fmt.Sprintf("user-%d", i), "t", bridgeMeta{}); err != nil {
				t.Fatalf("connection %d was refused: %v", i+1, err)
			}
		}
		if _, err := h.admit(100, "user-9", "t", bridgeMeta{}); !errors.Is(err, errTooManyConnections) {
			t.Fatalf("the fifth connection returned %v, want %v", err, errTooManyConnections)
		}
		if _, err := h.admit(200, "user-9", "t", bridgeMeta{}); err != nil {
			t.Fatalf("a connection to another workspace was refused: %v", err)
		}
	})

	t.Run("the seventeenth connection for one user is refused across workspaces", func(t *testing.T) {
		h := NewHub()
		for i := range maxConnsPerUser {
			if _, err := h.admit(int64(i/maxConnsPerWS), "user-1", "t", bridgeMeta{}); err != nil {
				t.Fatalf("connection %d was refused: %v", i+1, err)
			}
		}
		if _, err := h.admit(999, "user-1", "t", bridgeMeta{}); !errors.Is(err, errTooManyConnections) {
			t.Fatalf("the seventeenth connection returned %v, want %v", err, errTooManyConnections)
		}
	})

	t.Run("a connection that ends frees its place", func(t *testing.T) {
		h := NewHub()
		var conns []*connection
		for range maxConnsPerWS {
			c, _ := h.admit(100, "user-1", "t", bridgeMeta{})
			conns = append(conns, c)
		}
		conns[0].End(errBridgeBye)
		waitFor(t, func() bool { all, _, _ := h.count(); return all == maxConnsPerWS-1 })
		if _, err := h.admit(100, "user-1", "t", bridgeMeta{}); err != nil {
			t.Fatalf("a connection after one ended was refused: %v", err)
		}
		for _, c := range conns {
			c.End(errBridgeBye)
		}
		waitFor(t, func() bool { all, _, _ := h.count(); return all == 1 })
		if _, ws, user := h.count(); ws != 1 || user != 1 {
			t.Fatalf("the hub counted %d in the workspace and %d for the user, want 1 each", ws, user)
		}
	})

	t.Run("another workspace's connection id resumes nothing", func(t *testing.T) {
		h := NewHub()
		c, _ := h.admit(100, "user-1", "t", bridgeMeta{})
		if _, ok := h.lookup(c.ID(), 200, "user-1", ""); ok {
			t.Error("lookup from another workspace found the connection, want unknown")
		}
		if _, ok := h.lookup(c.ID(), 100, "user-2", ""); ok {
			t.Error("lookup by another user found the connection, want unknown")
		}
		if got, ok := h.lookup(c.ID(), 100, "user-1", ""); !ok || got != c {
			t.Error("lookup by its own workspace and user missed the connection")
		}
	})

	t.Run("a replacement takes its place even at the limit, and the old one is forgotten once", func(t *testing.T) {
		h := NewHub()
		var conns []*connection
		for range maxConnsPerWS {
			c, _ := h.admit(100, "user-1", "t", bridgeMeta{})
			conns = append(conns, c)
		}
		conns[0].End(errReplaced)
		fresh := h.replace(conns[0], "t", bridgeMeta{Agent: "codex"})
		h.mu.Lock()
		h.removeLocked(conns[0]) // what the old connection's own watcher does
		h.mu.Unlock()
		if all, ws, user := h.count(); all != maxConnsPerWS || ws != maxConnsPerWS || user != maxConnsPerWS {
			t.Fatalf("after a replace the hub held %d (%d in the workspace, %d for the user), want %d each", all, ws, user, maxConnsPerWS)
		}
		if fresh.Meta().Agent != "codex" || fresh.WorkspaceID() != 100 || fresh.UserID() != "user-1" || fresh.ID() == conns[0].ID() {
			t.Fatalf("the replacement was %+v in workspace %d for %s, want a new id with the new headers", fresh.Meta(), fresh.WorkspaceID(), fresh.UserID())
		}
	})

	t.Run("CloseAll sends server_shutdown and ends every connection", func(t *testing.T) {
		srv, engines, h := serveHub(t)
		ws := dial(t, srv, "")
		welcomeOf(t, readFrame(t, ws))
		e := <-engines
		idle, _ := h.Hub.admit(100, "user-1", "t", bridgeMeta{}) // one with no socket

		h.Hub.CloseAll("the server is shutting down")
		got, err := decodeControl([]byte(readFrame(t, ws)))
		if err != nil || got.Kind != "error" || got.Error != "server_shutdown" || got.Message != "the server is shutting down" {
			t.Fatalf("the bridge read %+v, want a server_shutdown error frame", got)
		}
		if code := closeCodeOf(t, ws); code != websocket.CloseGoingAway {
			t.Fatalf("the socket closed with %d, want %d", code, websocket.CloseGoingAway)
		}
		for _, c := range []*connection{e.c, idle} {
			<-c.Done()
		}
		waitFor(t, func() bool { all, _, _ := h.Hub.count(); return all == 0 })
	})

	t.Run("CloseAccount stops waiting for a teardown after releaseWait", func(t *testing.T) {
		shrink(t, &releaseWait, 30*time.Millisecond)
		h := NewHub()
		stuck, _ := h.admit(100, "user-1", "t", bridgeMeta{})
		stuck.engineRunning() // an engine that never finishes tearing down
		started := time.Now()
		if n := h.CloseAccount("user-1", "moved"); n != 1 {
			t.Fatalf("CloseAccount ended %d connections, want 1", n)
		}
		if took := time.Since(started); took > 2*time.Second {
			t.Fatalf("CloseAccount waited %v for a stuck teardown", took)
		}
		stuck, _ = h.admit(100, "user-3", "t", bridgeMeta{})
		stuck.engineRunning()
		h.CloseAll("bye") // nor does a shutdown wait for one
		if took := time.Since(started); took > 2*time.Second {
			t.Fatalf("CloseAll waited %v for a stuck teardown", took)
		}
		if loose := newConnection("x", 100, "user-1", bridgeMeta{}); loose.accountReleases() != 0 {
			t.Fatal("a connection no hub admitted counts releases")
		}
		if h.releasesOf("user-1") != 1 || h.releasesOf("user-2") != 0 {
			t.Fatalf("releases counted %d and %d, want 1 and 0", h.releasesOf("user-1"), h.releasesOf("user-2"))
		}
	})

	t.Run("CloseEvery ends every account's connections, and leaves the hub open", func(t *testing.T) {
		h := NewHub()
		a, _ := h.admit(100, "user-1", "t", bridgeMeta{})
		b, _ := h.admit(200, "user-2", "t", bridgeMeta{})
		h.CloseEvery("maintenance")
		<-a.Done()
		<-b.Done()
		if _, err := h.admit(100, "user-1", "t", bridgeMeta{}); err != nil {
			t.Fatalf("a bridge cannot come back: %v", err)
		}
	})

	t.Run("CloseAccount ends only that account's connections, as released, and leaves the hub open", func(t *testing.T) {
		srv, engines, h := serveHub(t)
		ws := dial(t, srv, "")
		welcomeOf(t, readFrame(t, ws))
		e := <-engines                                            // user-1's, with a socket
		idle, _ := h.Hub.admit(200, "user-1", "t", bridgeMeta{})  // user-1's, in its grace window
		other, _ := h.Hub.admit(100, "user-2", "t", bridgeMeta{}) // another account's

		if n := h.Hub.CloseAccount("user-1", "the account moved to another instance"); n != 2 {
			t.Fatalf("CloseAccount ended %d connections, want 2", n)
		}
		got, err := decodeControl([]byte(readFrame(t, ws)))
		if err != nil || got.Kind != "error" || got.Error != "server_shutdown" || got.Message != "the account moved to another instance" {
			t.Fatalf("the bridge read %+v, want a server_shutdown error frame, which it reconnects on", got)
		}
		if code := closeCodeOf(t, ws); code != websocket.CloseGoingAway {
			t.Fatalf("the socket closed with %d, want %d", code, websocket.CloseGoingAway)
		}
		for _, c := range []*connection{e.c, idle} {
			<-c.Done()
			if !errors.Is(c.Err(), errAccountReleased) {
				t.Fatalf("a connection ended with %v, want %v", c.Err(), errAccountReleased)
			}
		}
		waitFor(t, func() bool { all, _, _ := h.Hub.count(); return all == 1 })
		select {
		case <-other.Done():
			t.Fatal("another account's connection was ended")
		default:
		}
		if other.serverClosing() {
			t.Fatal("releasing an account closed the hub")
		}
		if n := h.Hub.CloseAccount("user-1", "again"); n != 0 {
			t.Fatalf("a second release ended %d connections, want 0", n)
		}

		// The account may move back here: its next link is let in and
		// served as any other.
		again := dial(t, srv, "")
		welcomeOf(t, readFrame(t, again))
		if e := <-engines; e.c.userID != "user-1" {
			t.Fatalf("the next link is %q's", e.c.userID)
		}
		waitFor(t, func() bool { all, _, user1 := h.Hub.count(); return all == 2 && user1 == 1 })
	})
}

// Accounts lists each user with a connection once.
func TestHubAccounts(t *testing.T) {
	h := NewHub()
	if got := h.Accounts(); len(got) != 0 {
		t.Fatalf("an empty hub lists %v", got)
	}
	for _, user := range []string{"user-1", "user-1", "user-2"} {
		if _, err := h.admit(100, user, "t", bridgeMeta{}); err != nil {
			t.Fatal(err)
		}
	}
	got := h.Accounts()
	slices.Sort(got)
	if !slices.Equal(got, []string{"user-1", "user-2"}) {
		t.Errorf("Accounts = %v", got)
	}
}
