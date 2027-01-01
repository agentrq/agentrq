// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A client that only POSTs is streamless from its handshake on, idle between
// its requests and not while one runs; opening its push stream ends that.
func TestStreamlessSession(t *testing.T) {
	release := make(chan struct{})
	srv := shServer(release)
	hs := httptest.NewServer(shHandler(srv, nil))
	t.Cleanup(hs.Close)
	resp, _ := shPost(t, hs.URL, shInit(1, "2025-11-25", "c"))
	id := resp.Header.Get("Mcp-Session-Id")
	ss := shSession(t, srv, id)
	hsess := ss.out.(*httpSession)
	if ss.Streaming() {
		t.Fatal("streaming before it opened its push stream")
	}

	if idle, streamless := ss.Streamless(); !streamless || idle > 5*time.Second {
		t.Fatalf("after its handshake: idle %v, streamless %v", idle, streamless)
	}

	hsess.mu.Lock()
	hsess.lastSeen = time.Now().Add(-time.Hour)
	hsess.mu.Unlock()
	if idle, streamless := ss.Streamless(); !streamless || idle < time.Hour {
		t.Fatalf("an hour after its last request: idle %v, streamless %v", idle, streamless)
	}

	done := make(chan string, 1)
	go func() {
		_, body := shPost(t, hs.URL, shCall(2, "block", ""), "Mcp-Session-Id", id, "Mcp-Protocol-Version", "2025-11-25")
		done <- body
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		hsess.mu.Lock()
		running := hsess.inFlight
		hsess.mu.Unlock()
		if running == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the call never started")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if idle, streamless := ss.Streamless(); !streamless || idle != 0 {
		t.Fatalf("while a call runs: idle %v, streamless %v", idle, streamless)
	}
	close(release)
	if body := <-done; !strings.Contains(body, "released") {
		t.Fatalf("the call answered %q", body)
	}
	if idle, streamless := ss.Streamless(); !streamless || idle > 5*time.Second {
		t.Fatalf("after the call: idle %v, streamless %v", idle, streamless)
	}

	get := shOpen(t, hs.URL, http.MethodGet, "", "Mcp-Session-Id", id, "Accept", "text/event-stream")
	get.next(t)
	if _, streamless := ss.Streamless(); streamless || !ss.Streaming() {
		t.Fatal("streamless with its push stream open")
	}
	get.cancel()
	time.Sleep(50 * time.Millisecond)
	if ss.Streaming() {
		t.Fatal("streaming once its push stream closed")
	}
	if _, streamless := ss.Streamless(); streamless {
		t.Fatal("streamless again once its push stream closed: a client that had one must reopen it")
	}
}

// Only a stateful Streamable HTTP session can be streamless.
func TestStreamlessOtherTransports(t *testing.T) {
	for name, ss := range map[string]*ServerSession{
		"stateless": {out: &httpSession{stateless: true}},
		"in memory": {out: &fakeOut{}},
	} {
		if idle, streamless := ss.Streamless(); streamless || idle != 0 {
			t.Errorf("%s: idle %v, streamless %v", name, idle, streamless)
		}
		if ss.Streaming() != (name == "in memory") {
			t.Errorf("%s: streaming %v", name, ss.Streaming())
		}
	}
}
