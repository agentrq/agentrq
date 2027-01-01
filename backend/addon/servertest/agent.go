// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/mustafaturan/monoflake"
)

// Agent is a workspace's agent, connected to the server over MCP.
type Agent struct {
	s       *Server
	token   string
	session string
	lastID  int
	headers map[string]string // sent with every request
}

// Agent connects an agent to the account's workspace.
func (s *Server) Agent(userID, workspaceID int64) *Agent {
	s.t.Helper()
	token, err := s.tokens.CreateMCPToken(monoflake.ID(userID).String(), "", monoflake.ID(workspaceID).String(), "access")
	s.must(err)
	a := &Agent{s: s, token: token}
	a.call("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "servertest", "version": "1.0.0"},
	})
	return a
}

// Tool calls a tool the server gives the workspace's agents, or an add-on
// does, with an action and its payload. It answers the text the agent reads,
// and whether the tool refused.
func (a *Agent) Tool(name, action string, payload map[string]any) (text string, refused bool) {
	a.s.t.Helper()
	var result struct {
		Content []struct{ Text string }
		IsError bool
	}
	a.s.must(json.Unmarshal(a.call("tools/call", map[string]any{
		"name": name, "arguments": map[string]any{"action": action, "payload": payload},
	}), &result))
	parts := make([]string, len(result.Content))
	for i, c := range result.Content {
		parts[i] = c.Text
	}
	return strings.Join(parts, "\n"), result.IsError
}

// call sends one MCP request, and answers its result.
func (a *Agent) call(method string, params map[string]any) json.RawMessage {
	a.s.t.Helper()
	a.lastID++
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": a.lastID, "method": method, "params": params})
	a.s.must(err)
	r := httptest.NewRequest(http.MethodPost, "http://localhost/mcp/workspace", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+a.token)
	for name, value := range a.headers {
		r.Header.Set(name, value)
	}
	if a.session != "" {
		r.Header.Set("Mcp-Session-Id", a.session)
	}
	w := httptest.NewRecorder()
	a.s.ServeHTTP(w, r)
	if id := w.Header().Get("Mcp-Session-Id"); id != "" {
		a.session = id
	}
	// The answer is one event of a stream, or plain JSON.
	for _, line := range strings.Split(w.Body.String(), "\n") {
		var answer struct{ Result json.RawMessage }
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &answer) == nil && answer.Result != nil {
			return answer.Result
		}
	}
	a.s.t.Fatalf("the agent's %s answered %d %s", method, w.Code, w.Body)
	return nil
}
