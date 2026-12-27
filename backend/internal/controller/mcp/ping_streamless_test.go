// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// pingTestSession opens a session on a workspace server the way a client
// that only POSTs does. call makes a tool call on it.
func pingTestSession(t *testing.T) (ps *WorkspaceServer, url, session string, call func() (int, string)) {
	t.Helper()
	ps, srv := newProtocolTestWorkspace(t)
	session, call = postOnlySession(t, srv.URL)
	return ps, srv.URL, session, call
}

// postOnlySession opens another such session on the server at url.
func postOnlySession(t *testing.T, url string) (session string, call func() (int, string)) {
	t.Helper()
	const version = "2025-11-25"
	status, out, hdr := mcpPost(t, url, map[string]string{"MCP-Protocol-Version": version},
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+
			`","capabilities":{},"clientInfo":{"name":"post-only","version":"1"}}}`)
	if status != http.StatusOK {
		t.Fatalf("initialize: got %d: %s", status, out)
	}
	session = hdr.Get("Mcp-Session-Id")
	headers := map[string]string{"MCP-Protocol-Version": version, "Mcp-Session-Id": session}
	mcpPost(t, url, headers, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	call = func() (int, string) {
		status, out, _ := mcpPost(t, url, headers,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"help","arguments":{}}}`)
		return status, string(out)
	}
	return session, call
}

// settle gives an eviction pingSessions started time to land.
func settle() { time.Sleep(200 * time.Millisecond) }

// A client that never opens a push stream keeps its session through the
// pings: one ping round once closed it, and every call after was 404
// "session not found" for the rest of the task.
func TestPingSessionsKeepsStreamlessSession(t *testing.T) {
	ps, _, _, call := pingTestSession(t)
	if status, out := call(); status != http.StatusOK {
		t.Fatalf("first call: %d %s", status, out)
	}
	ps.pingSessions(streamlessSessionTTL, sessionPingTimeout)
	settle()
	if status, out := call(); status != http.StatusOK || strings.Contains(out, "session not found") {
		t.Fatalf("the call after a ping round: %d %s", status, out)
	}
}

// One left idle past the TTL goes.
func TestPingSessionsClosesIdleStreamlessSession(t *testing.T) {
	ps, _, _, call := pingTestSession(t)
	ps.pingSessions(0, sessionPingTimeout)
	settle()
	if status, out := call(); status != http.StatusNotFound || !strings.Contains(out, "session not found") {
		t.Fatalf("the call after its session idled out: %d %s", status, out)
	}
}

// Past maxStreamlessSessions, the longest idle go first.
func TestPingSessionsCapsStreamlessSessions(t *testing.T) {
	ps, url, _, older := pingTestSession(t)
	time.Sleep(20 * time.Millisecond)
	_, newer := postOnlySession(t, url)
	old := maxStreamlessSessions
	maxStreamlessSessions = 1
	t.Cleanup(func() { maxStreamlessSessions = old })
	ps.pingSessions(streamlessSessionTTL, sessionPingTimeout)
	if status, out := older(); status != http.StatusNotFound {
		t.Fatalf("the longest idle session past the cap: %d %s", status, out)
	}
	if status, out := newer(); status != http.StatusOK {
		t.Fatalf("the session within the cap: %d %s", status, out)
	}
}

// A client whose push stream is gone is still evicted, so that it opens a
// new session, push stream and all, rather than carrying on deaf.
func TestPingSessionsEvictsSessionThatLostItsStream(t *testing.T) {
	ps, url, session, call := pingTestSession(t)
	_, cancel := openPushStream(t, url, session)
	cancel()
	settle()
	ps.pingSessions(streamlessSessionTTL, sessionPingTimeout)
	settle()
	if status, out := call(); status != http.StatusNotFound || !strings.Contains(out, "session not found") {
		t.Fatalf("the call after its push stream closed: %d %s", status, out)
	}
}

// A client that came back on a new stream while the old one's ping went
// unanswered keeps its session, and the stream it has just been given.
func TestPingSessionsKeepsSessionBackOnANewStream(t *testing.T) {
	ps, url, session, call := pingTestSession(t)
	old := sessionPingTimeout
	sessionPingTimeout = 600 * time.Millisecond
	t.Cleanup(func() { sessionPingTimeout = old })
	_, cancel := openPushStream(t, url, session)
	ps.pingSessions(streamlessSessionTTL, sessionPingTimeout)
	settle() // the ping is out
	cancel()
	settle()
	openPushStream(t, url, session)
	time.Sleep(500 * time.Millisecond) // its time is up
	if status, out := call(); status != http.StatusOK {
		t.Fatalf("the call after the old stream's ping failed: %d %s", status, out)
	}
}

// A client back while its dead stream is pinged waits for that same ping, and
// gets its new stream at the moment the ping fails: never may the eviction
// close it. Many at once, as each has only a chance to meet it.
func TestPingSessionsLeavesTheStreamAClientIsBeingGiven(t *testing.T) {
	p := startSessionProcess(t, auth.NewTokenService(auth.TokenConfig{APISecret: "api", MCPSecret: "mcp"}))
	ps, url := p.ps, p.server.URL
	const clients = 40
	sessions := make([]string, clients)
	for i := range sessions {
		sessions[i], _ = postOnlySession(t, url)
		openPushStream(t, url, sessions[i]) // answers no ping
	}
	ended := make(chan error, clients)
	ps.pingSessions(streamlessSessionTTL, 500*time.Millisecond)
	for _, session := range sessions {
		go func() { ended <- holdPushStream(url, session, time.Second) }()
	}
	for range clients {
		if err := <-ended; err != nil {
			t.Error(err)
		}
	}
}

// holdPushStream opens the session's push stream, and fails unless it stays
// open for as long as given.
func holdPushStream(url, session string, long time.Duration) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", session)
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET answered %d", resp.StatusCode)
	}
	held := time.AfterFunc(long, cancel)
	_, err = io.Copy(io.Discard, resp.Body)
	if held.Stop() {
		return fmt.Errorf("the new stream was closed: %v", err)
	}
	return nil
}

// A client that answers a ping with an error is still there: it keeps its
// session.
func TestPingSessionsKeepsSessionAnsweringWithAnError(t *testing.T) {
	ps, url, session, call := pingTestSession(t)
	push, _ := openPushStream(t, url, session)
	ps.pingSessions(streamlessSessionTTL, sessionPingTimeout)
	var ping struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	for ping.Method != "ping" {
		line, err := push.ReadString('\n')
		if err != nil {
			t.Fatalf("no ping came: %v", err)
		}
		if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok {
			_ = json.Unmarshal([]byte(data), &ping)
		}
	}
	answer := `{"jsonrpc":"2.0","id":` + string(ping.ID) + `,"error":{"code":-32603,"message":"busy"}}`
	if status, out, _ := mcpPost(t, url, map[string]string{"MCP-Protocol-Version": "2025-11-25", "Mcp-Session-Id": session}, answer); status != http.StatusAccepted {
		t.Fatalf("the answer was refused: %d %s", status, out)
	}
	settle()
	if status, out := call(); status != http.StatusOK {
		t.Fatalf("the call after an answered ping: %d %s", status, out)
	}
}

// openPushStream opens the session's push stream and waits until it is open.
func openPushStream(t *testing.T, url, session string) (*bufio.Reader, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", session)
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	stop := func() { cancel(); resp.Body.Close() }
	t.Cleanup(stop)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET answered %d", resp.StatusCode)
	}
	r := bufio.NewReader(resp.Body)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatalf("the push stream never opened: %v", err)
	}
	return r, stop
}

// StartPing runs a round every pingInterval.
func TestStartPingRunsRounds(t *testing.T) {
	ps, _, _, call := pingTestSession(t)
	oldTTL, oldInterval := streamlessSessionTTL, pingInterval
	streamlessSessionTTL, pingInterval = 0, 10*time.Millisecond
	t.Cleanup(func() { streamlessSessionTTL, pingInterval = oldTTL, oldInterval })
	ps.StartPing()
	t.Cleanup(ps.Close)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if status, _ := call(); status == http.StatusNotFound {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no ping round closed the idle session")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
