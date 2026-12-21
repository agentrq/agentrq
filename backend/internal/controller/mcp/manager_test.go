// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"net/http"
	"slices"
	"testing"
)

func TestManager(t *testing.T) {
	newCount := 0
	newFn := func(workspaceID int64, userID string) *WorkspaceServer {
		newCount++
		return &WorkspaceServer{workspaceID: workspaceID, userID: userID}
	}

	m := NewManager(newFn)

	// Test Get - new server
	srv1 := m.Get(1, "user1")
	if srv1 == nil {
		t.Fatal("expected server 1 to be not nil")
	}
	if srv1.workspaceID != 1 || srv1.userID != "user1" {
		t.Errorf("unexpected server 1 metadata: %d, %s", srv1.workspaceID, srv1.userID)
	}
	if newCount != 1 {
		t.Errorf("expected newFn to be called once, got %d", newCount)
	}

	// Test Get - existing server
	srv1Repeat := m.Get(1, "user1")
	if srv1Repeat != srv1 {
		t.Error("expected to get same server instance")
	}
	if newCount != 1 {
		t.Errorf("expected newFn not to be called again, got %d", newCount)
	}

	// Test Get - different workspace
	srv2 := m.Get(2, "user1")
	if srv2 == nil {
		t.Fatal("expected server 2 to be not nil")
	}
	if srv2.workspaceID != 2 {
		t.Errorf("expected workspace ID 2, got %d", srv2.workspaceID)
	}
	if newCount != 2 {
		t.Errorf("expected newFn to be called twice, got %d", newCount)
	}

	// Test IsAgentConnected - not found
	if m.IsAgentConnected(3) {
		t.Error("expected false for nonexistent server")
	}

	// Test IsAgentConnected - found
	srv1.agentConnections.Store(1)
	if !m.IsAgentConnected(1) {
		t.Error("expected true when agent is connected")
	}

	// Test Remove
	m.Remove(1)
	if m.IsAgentConnected(1) {
		t.Error("expected false after removal")
	}

	// Test Get after Remove - should create new
	srv1New := m.Get(1, "user1")
	if srv1New == srv1 {
		t.Error("expected a new server instance after removal")
	}
	if newCount != 3 {
		t.Errorf("expected newFn to be called three times, got %d", newCount)
	}
}

// A workspace nothing is connected to cannot be asked to stop anything.
func TestManager_SupportsStop(t *testing.T) {
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		return &WorkspaceServer{workspaceID: workspaceID, userID: userID}
	})

	if m.SupportsStop(1) {
		t.Error("expected false for a workspace with no server running")
	}

	srv := m.Get(1, "user1")
	if m.SupportsStop(1) {
		t.Error("expected false with nothing connected to the server")
	}
	if srv == nil {
		t.Fatal("expected a server")
	}
}

func TestManager_ConnectionCount(t *testing.T) {
	first, a := newProtocolTestWorkspace(t)
	second, b := newProtocolTestWorkspace(t)
	m := NewManager(func(id int64, _ string) *WorkspaceServer {
		return map[int64]*WorkspaceServer{1: first, 2: second}[id]
	})
	m.Get(1, "alice")
	m.Get(2, "bob")
	check := func(want int) {
		t.Helper()
		if got := m.ConnectionCount(); got != want {
			t.Errorf("got %d open streams, want %d", got, want)
		}
	}
	session, _ := postOnlySession(t, a.URL)
	other, _ := postOnlySession(t, b.URL)
	check(0)
	_, stop := openPushStream(t, a.URL, session)
	check(1)
	// GET also accepts a list of media types.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, b.URL, nil)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Session-Id", other)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("open stream: %s", res.Status)
	}
	check(2)

	// Releasing a workspace stops its poller but does not end its HTTP request.
	m.Remove(1)
	check(2)
	stop()
	a.Close() // wait for the handler to finish
	check(1)
	res.Body.Close()
	b.Close()
	check(0)
}

// The manager hands a task over through its workspace's server, which appends
// and records the notes; with no server to make, the body goes alone.
func TestManager_AgentTaskBody(t *testing.T) {
	var recorded [3]int64
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		if workspaceID != 1 {
			return nil
		}
		srv := &WorkspaceServer{workspaceID: workspaceID, userID: userID}
		srv.SetWorkspaceNotes(func(context.Context) string { return "Keep me posted." }, func(_ context.Context, taskID, id int64, _ string) {
			recorded = [3]int64{workspaceID, taskID, id}
		})
		return srv
	})
	ctx := context.Background()

	if got := m.AgentTaskBody(ctx, 1, "user1", 7, 3, "Do it."); got != "Do it.\n\nKeep me posted." {
		t.Errorf("AgentTaskBody = %q, want the body then the notes", got)
	}
	if recorded != [3]int64{1, 7, 3} {
		t.Errorf("recorded %v, want workspace 1, task 7, note 3", recorded)
	}
	if got := m.AgentTaskBody(ctx, 2, "user1", 7, 3, "Do it."); got != "Do it." {
		t.Errorf("with no server, AgentTaskBody = %q, want the body alone", got)
	}
}

// Accounts lists each owner with a server once; a server that could not be
// made counts for no one.
func TestManager_Accounts(t *testing.T) {
	m := NewManager(func(workspaceID int64, userID string) *WorkspaceServer {
		if workspaceID == 9 {
			return nil
		}
		return &WorkspaceServer{workspaceID: workspaceID, userID: userID}
	})
	m.Get(1, "alice")
	m.Get(2, "alice")
	m.Get(3, "bob")
	m.Get(9, "carol")
	got := m.Accounts()
	slices.Sort(got)
	if !slices.Equal(got, []string{"alice", "bob"}) {
		t.Errorf("Accounts = %v", got)
	}
}
