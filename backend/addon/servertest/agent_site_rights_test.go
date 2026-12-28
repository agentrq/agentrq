// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// A website alice shares from her Chrome runs signed in as her, so while
// others work in her account no agent calls its tools: they could ask for the
// call, and answer the question it puts.
func TestWhileOthersWorkInAnAccountNoAgentUsesItsSharedSites(t *testing.T) {
	const site = "https://mail.example.com"
	c := &company{}
	s := c.start(t, false)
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

	agent := s.Agent(alice, api)
	call := func(name string) (string, bool) {
		return agent.Tool("siteTools", "call", map[string]any{"taskId": b62(1), "site": site, "tool": name, "arguments": map[string]any{}})
	}
	if text, refused := call("read_mail"); refused || ran.Load() != 1 {
		t.Fatalf("alone: %s, ran %d", text, ran.Load())
	}

	c.set(true, nil)
	for _, name := range []string{"read_mail", "send_mail"} {
		if text, refused := call(name); !refused || !strings.Contains(text, auth.ErrAgentNotOwner.Error()) || ran.Load() != 1 {
			t.Errorf("shared, %s: %s, ran %d", name, text, ran.Load())
		}
	}
	// What the browser has is still listed.
	if text, refused := agent.Tool("siteTools", "search", map[string]any{}); refused || !strings.Contains(text, "read_mail") {
		t.Errorf("shared, search: %s", text)
	}

	c.set(false, nil)
	if text, refused := call("read_mail"); refused || ran.Load() != 2 {
		t.Errorf("alone again: %s, ran %d", text, ran.Load())
	}
}
