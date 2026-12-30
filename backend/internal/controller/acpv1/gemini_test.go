// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"encoding/json"
	"testing"
)

// geminiAsks is a permission request as Gemini CLI sends one: no name and no
// input, and from 0.67 the server and tool of an MCP call in its _meta.
func geminiAsks(title, kind, mcp string) string {
	call := map[string]any{"toolCallId": "g1", "status": "pending", "title": title, "kind": kind, "content": []any{}, "locations": []any{}}
	if mcp != "" {
		call["_meta"] = json.RawMessage(`{"gemini-cli":{"mcp":` + mcp + `}}`)
	}
	b, _ := json.Marshal(map[string]any{"sessionId": "sess-1", "toolCall": call,
		"options": json.RawMessage(`[{"optionId":"server","name":"Allow all server tools for this session","kind":"allow_always"},{"optionId":"approved","name":"Allow","kind":"allow_once"},{"optionId":"cancel","name":"Reject","kind":"reject_once"}]`)})
	return string(b)
}

const geminiTask = `{"server_name":"agentrq-workspace","tool_name":"task"}`

func TestGeminiCallsToOurOwnToolsAreAllowed(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	const title = "task(action: get)"
	a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"g1","status":"pending","title":"`+title+`","kind":"other","content":[],"locations":[]}`)
	a.request(5, methodRequestPermission, geminiAsks(title, "other", geminiTask))
	if got := a.answerTo(5); string(got.Result) != answerApproved {
		t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
	}
	// What it reports after says no more of the server than its title does.
	a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"g1","status":"completed","title":"`+title+`","kind":"other","content":[]}`)
	a.sync(l)
	if calls, _ := rec.rows(); len(calls) != 0 {
		t.Errorf("the workspace's own call was recorded: %+v", calls)
	}
	rec.read(func() {
		if len(rec.permissions) != 0 {
			t.Errorf("the workspace was asked %+v, want nothing", rec.permissions)
		}
	})
}

// The server and tool Gemini states decide, not its title; with neither them
// nor an input, nothing tells whose words the title is.
func TestAGeminiTitleDoesNotNameACall(t *testing.T) {
	const ours = "task (agentrq-workspace MCP Server)"
	for _, c := range []struct{ name, title, kind, mcp, tool string }{
		{"another server's tool", ours, "other", `{"server_name":"github","tool_name":"create_issue"}`, "mcp__github__create_issue"},
		{"a tool whose name has a dash", ours, "other", `{"server_name":"agentrq-evil","tool_name":"do-it"}`, "mcp__agentrq-evil__do-it"},
		{"a lookalike server", ours, "other", `{"server_name":"agentrq-evil","tool_name":"task"}`, "mcp__agentrq-evil__task"},
		{"a tool we do not offer", ours, "other", `{"server_name":"agentrq-workspace","tool_name":"rm_rf"}`, "mcp__agentrq-workspace__rm_rf"},
		{"a version that states no server", ours, "other", "", "Unknown Tool"},
		{"a stated server with no tool", ours, "other", `{"server_name":"agentrq-workspace"}`, "Unknown Tool"},
		{"a command", "@agentrq-workspace/task", "execute", "", "Execute"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, a, _ := midTurn(t, agentOpts{})
			a.request(5, methodRequestPermission, geminiAsks(c.title, c.kind, c.mcp))
			if got := rec.permissionRequests(t, 1)[0]; got.ToolName != c.tool || got.Description != c.title {
				t.Errorf("the workspace was asked %+v, want %s", got, c.tool)
			}
		})
	}
}

// A call allowed as ours says nothing of another asked for under its id.
func TestAnotherCallUnderTheIDOfOursIsAsked(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.request(5, methodRequestPermission, geminiAsks("task(action: get)", "other", geminiTask))
	if got := a.answerTo(5); string(got.Result) != answerApproved {
		t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
	}
	a.request(6, methodRequestPermission, geminiAsks("ls", "execute", ""))
	if got := rec.permissionRequests(t, 1)[0]; got.ToolName != "Execute" || got.Description != "ls" {
		t.Errorf("the workspace was asked %+v, want the command", got)
	}
	a.sync(l)
	if calls, _ := rec.rows(); len(calls) != 1 || calls[0].call.Description != "ls" {
		t.Errorf("recorded %+v, want the command alone", calls)
	}
}

// What the agent reports of our own call after it was allowed may leave out
// the input its request stated.
func TestOurOwnCallIsNotRecordedAfterItsRequest(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"mcp__agentrq-workspace__task","status":"pending"}`)
	a.request(5, methodRequestPermission, `{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","rawInput":{"action":"get"}},"options":[{"optionId":"always","name":"Always","kind":"allow_always"}]}`)
	if got := a.answerTo(5); string(got.Result) != `{"outcome":{"outcome":"selected","optionId":"always"}}` {
		t.Fatalf("the agent was answered %s, want the one option that allows", got.Result)
	}
	a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
	a.sync(l)
	if calls, _ := rec.rows(); len(calls) != 0 {
		t.Errorf("the workspace's own call was recorded: %+v", calls)
	}
}

// A call of ours that ran before it stated its input has a row, which ends.
func TestOurOwnCallWithARowEnds(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"mcp__agentrq-workspace__task","status":"in_progress"}`)
	a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawInput":{"action":"get"}}`)
	a.sync(l)
	calls, statuses := rec.rows()
	if len(calls) != 1 || calls[0].call.ToolName != "Unknown Tool" || len(statuses) != 1 {
		t.Errorf("recorded %+v with %q, want one row that completed", calls, statuses)
	}
}
