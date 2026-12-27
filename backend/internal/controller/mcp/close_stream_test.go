// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// A server removed, as a fence removes it, ends the push stream an agent
// holds open on it, so the agent comes back to the server built in its place.
func TestClosingAServerEndsItsPushStreams(t *testing.T) {
	ps := NewWorkspaceServer(
		1, 0, "user", "http://localhost",
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		eventbus.New(), nil, nil, "icon", "name", "desc", nil, nil, nil, nil,
	)
	srv := httptest.NewServer(ps.Handler())
	t.Cleanup(srv.Close)

	send := func(method, session, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL, strings.NewReader(body))
		req.Header.Set("Accept", "application/json, text/event-stream")
		if method == http.MethodGet {
			req.Header.Set("Accept", "text/event-stream")
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
		if session != "" {
			req.Header.Set("Mcp-Session-Id", session)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	first := send(http.MethodPost, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	session := first.Header.Get("Mcp-Session-Id")
	_, _ = io.ReadAll(first.Body)
	_ = send(http.MethodPost, session, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	stream := send(http.MethodGet, session, "")
	if stream.StatusCode != http.StatusOK || ps.agentConnections.Load() != 1 {
		t.Fatalf("stream = %d with %d connections", stream.StatusCode, ps.agentConnections.Load())
	}

	ended := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(stream.Body)
		ended <- err
	}()
	select {
	case err := <-ended:
		t.Fatalf("the stream ended before the close: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	ps.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream is still open")
	}
	deadline := time.Now().Add(5 * time.Second)
	for ps.agentConnections.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("still counted as connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
