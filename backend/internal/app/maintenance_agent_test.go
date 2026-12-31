// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// An agent that is connected as maintenance begins stays so: its stream is
// held, its session lives on, and it hears of the next task by itself.
func TestAnAgentGoesOnAfterMaintenance(t *testing.T) {
	shortMaintenance(t)
	a := newTestApp(t, unthrottled)
	admin, me := signIn(t, a, "/auth/admin/login"), signIn(t, a, "/api/v1/auth/root/login")
	_, _, body := me.call(http.MethodPost, "/api/v1/workspaces", map[string]any{"workspace": map[string]string{"name": "w"}})
	var made struct{ Workspace struct{ ID string } }
	var given struct{ Token string }
	_ = json.Unmarshal([]byte(body), &made)
	_, _, body = me.call(http.MethodGet, "/api/v1/workspaces/"+made.Workspace.ID+"/token", nil)
	if err := json.Unmarshal([]byte(body), &given); err != nil || given.Token == "" {
		t.Fatalf("a token: %s", body)
	}
	const url = "http://localhost/mcp/workspace"
	session := mcpHostOpen(t, a, url, given.Token, true)

	real := httptest.NewServer(a.Handler())
	defer real.Close()
	defer real.CloseClientConnections()
	// stream opens the session's push stream and answers its lines.
	stream := func() <-chan string {
		t.Helper()
		rq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, real.URL+"/mcp/workspace", nil)
		rq.Header = http.Header{"Accept": {"text/event-stream"}, "Authorization": {"Bearer " + given.Token}, "Mcp-Session-Id": {session}}
		rs, err := http.DefaultClient.Do(rq)
		if err != nil || rs.StatusCode != http.StatusOK {
			t.Fatalf("the stream: %v %v", rs, err)
		}
		lines := make(chan string, 64)
		go func() {
			defer close(lines)
			defer rs.Body.Close()
			for in := bufio.NewScanner(rs.Body); in.Scan(); {
				lines <- in.Text()
			}
		}()
		return lines
	}
	next := func(lines <-chan string, want string) bool {
		t.Helper()
		for late := time.After(20 * time.Second); ; {
			select {
			case line, ok := <-lines:
				if !ok {
					return want == "" // it ended
				}
				if want != "" && strings.Contains(line, want) {
					return true
				}
			case <-late:
				t.Fatalf("never on the stream: %q", want)
			}
		}
	}

	before := stream()
	admin.shut()
	select {
	case _, ok := <-before:
		if !ok {
			t.Error("the stream ended as maintenance began")
		}
	default:
	}
	if code, _, body := staticMCPPost(a, url, given.Token, session, `{"jsonrpc":"2.0","id":1,"result":{}}`); code != http.StatusAccepted {
		t.Errorf("an answer to a ping: %d %s", code, body)
	}
	if code, _, body := staticMCPPost(a, url, given.Token, session, `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"help","arguments":{}}}`); code != http.StatusServiceUnavailable || !strings.Contains(body, `"id":9`) {
		t.Errorf("a tool call: %d %s", code, body)
	}
	held := stream()
	if !next(held, ": maintenance") {
		t.Error("the stream is not held")
	}
	if code, _, body := admin.call(http.MethodPost, "/admin/v1/maintenance/end", nil); code != http.StatusOK {
		t.Fatalf("end: %d %s", code, body)
	}
	if !next(held, "") {
		t.Error("the held stream was not let go")
	}
	code, _, body := me.call(http.MethodPost, "/api/v1/workspaces/"+made.Workspace.ID+"/tasks",
		map[string]any{"task": map[string]string{"title": "after it", "body": "b", "createdBy": "human", "assignee": "agent", "status": "notstarted"}})
	var task struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(body), &task); err != nil || code/100 != 2 {
		t.Fatalf("a task: %d %s", code, body)
	}
	if !next(before, "[Task "+task.Task.ID+"]") {
		t.Error("the agent never heard of the next task")
	}
	if code, _, body := staticMCPPost(a, url, given.Token, session, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"help","arguments":{}}}`); code != http.StatusOK {
		t.Errorf("a tool call after: %d %s", code, body)
	}
}
