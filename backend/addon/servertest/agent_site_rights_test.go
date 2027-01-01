// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

func TestSiteToolCallChecksAccessToTheSelectedAccount(t *testing.T) {
	const site = "https://mail.example.com"
	m := &team{}
	s := m.start(t)
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)

	chrome, _ := connect(t, s, srv.URL, "b1")
	tool := func(name string, reads bool) map[string]any {
		return map[string]any{"name": name, "description": "Mail.", "inputSchema": map[string]any{"type": "object"}, "annotations": map[string]any{"readOnlyHint": reads}}
	}
	s.must(chrome.ws.WriteJSON(map[string]any{"type": "announce", "origin": site, "workspaceId": b62(api), "tools": []any{tool("read_mail", true), tool("send_mail", false)}}))
	chrome.done()
	s.must(chrome.ws.SetReadDeadline(time.Time{}))
	var ran atomic.Int32
	go func() {
		for {
			var f map[string]any
			if chrome.ws.ReadJSON(&f) != nil {
				return
			}
			if f["type"] == "call" {
				ran.Add(1)
				_ = chrome.ws.WriteJSON(map[string]any{"type": "result", "callId": f["callId"], "text": "read as alice"})
			}
		}
	}()

	token, err := s.tokens.CreateMCPToken(b62(alice), auth.Member(b62(bob)), b62(api), "access")
	s.must(err)
	agent := workspaceAgent(s, token)
	text, refused := agent.Tool("siteTools", "call", map[string]any{"site": site, "tool": "read_mail", "arguments": map[string]any{}, "taskId": b62(1)})
	if refused || !strings.Contains(text, "read as alice") || ran.Load() != 1 {
		t.Fatalf("authorized: %s", text)
	}
	m.set(false, nil)
	if w := as(s, http.MethodPost, "/mcp/workspace", token, "application/json", initialize); w.Code != http.StatusUnauthorized || ran.Load() != 1 {
		t.Fatalf("denied: %d %s", w.Code, w.Body)
	}
}
