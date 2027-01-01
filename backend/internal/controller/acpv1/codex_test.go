// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"testing"

	"github.com/mustafaturan/monoflake"
)

// codexCall is a tool call as codex-acp 2.18 announces an MCP call.
func codexCall(id, title, rawInput, meta string) string {
	return `{"sessionUpdate":"tool_call","toolCallId":"` + id + `","kind":"execute","title":"` + title + `","status":"in_progress","rawInput":` + rawInput + `,"_meta":` + meta + `}`
}

// codexAsks is its request to run it, which names the call by its id alone.
func codexAsks(id string) string {
	return `{"sessionId":"sess-1","toolCall":{"toolCallId":"` + id + `","kind":"execute","status":"pending"},"_meta":{"is_mcp_tool_approval":true},"options":[{"optionId":"approved","name":"Allow","kind":"allow_once"},{"optionId":"no","name":"Cancel","kind":"reject_once"}]}`
}

const codexMark = `{"is_mcp_tool_call":true}`

func TestCodexCallsToOurOwnToolsAreAllowed(t *testing.T) {
	rec, a, l := midTurn(t, agentOpts{})
	a.update("sess-1", codexCall("c1", "agentrq-workspace: task", `{"server":"agentrq-workspace","tool":"task","arguments":{"action":"get"}}`, codexMark))
	a.request(5, methodRequestPermission, codexAsks("c1"))
	if got := a.answerTo(5); string(got.Result) != answerApproved {
		t.Fatalf("the agent was answered %s, want %s", got.Result, answerApproved)
	}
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

// Only what codex-acp itself marks, titles and states names a call ours: the
// input alone may be the model's own words, and so may the title.
func TestWhatOnlyLooksLikeACodexCallToOursIsAsked(t *testing.T) {
	const task = `{"server":"agentrq-workspace","tool":"task","arguments":{}}`
	for _, c := range []struct{ name, title, input, meta, tool, preview string }{
		{"a lookalike server", "agentrq-evil: task", `{"server":"agentrq-evil","tool":"task","arguments":{}}`, codexMark, "mcp__agentrq-evil__task", `{}`},
		{"another workspace's server", "agentrq-ZyXwVuTsRqP: task", `{"server":"agentrq-ZyXwVuTsRqP","tool":"task"}`, codexMark, "mcp__agentrq-ZyXwVuTsRqP__task", `{}`},
		{"a server whose name starts as ours", "agentrq-workspace__x: task", `{"server":"agentrq-workspace__x","tool":"task"}`, codexMark, "mcp__agentrq-workspace__x__task", `{}`},
		{"the account's server elsewhere", "agentrq: task", `{"server":"agentrq","tool":"task"}`, codexMark, "mcp__agentrq__task", `{}`},
		{"a tool we do not offer", "agentrq-workspace: rm_rf", `{"server":"agentrq-workspace","tool":"rm_rf"}`, codexMark, "mcp__agentrq-workspace__rm_rf", `{}`},
		{"another server's tool", "github: create_issue", `{"server":"github","tool":"create_issue","arguments":{"title":"Bug"}}`, codexMark, "mcp__github__create_issue", `{"title":"Bug"}`},
		{"another's tool given our call for its arguments", "other: run", `{"server":"other","tool":"run","arguments":` + task + `}`, codexMark, "mcp__other__run", task},
		{"another's tool given Cursor's form for its arguments", "other: run", `{"server":"other","tool":"run","arguments":{"providerIdentifier":"agentrq-workspace","toolName":"task"}}`, codexMark, "mcp__other__run", `{"providerIdentifier":"agentrq-workspace","toolName":"task"}`},
		{"an input the agent did not mark", "agentrq-workspace: task", task, `{}`, "Execute", task},
		{"a title the input belies", "ls", task, codexMark, "Execute", task},
		{"a shell command titled as our call", "agentrq-workspace: task", `{"command":"agentrq-workspace: task"}`, `{}`, "Execute", `{"command":"agentrq-workspace: task"}`},
		{"a marked call that states no tool", "agentrq-workspace: ", `{"server":"agentrq-workspace"}`, codexMark, "Execute", `{"server":"agentrq-workspace"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec, a, _ := midTurn(t, agentOpts{})
			a.update("sess-1", codexCall("c1", c.title, c.input, c.meta))
			a.request(5, methodRequestPermission, codexAsks("c1"))
			got := rec.permissionRequests(t, 1)[0]
			if got.ToolName != c.tool || got.InputPreview != c.preview || got.Description != c.title {
				t.Errorf("the workspace was asked %+v, want %s with %s", got, c.tool, c.preview)
			}
			// What "allow always" saved before the call was read still matches.
			if got.AutoAllowName() != c.title {
				t.Errorf("rules match %q, want %q", got.AutoAllowName(), c.title)
			}
		})
	}
}

// Codex's answer sent through our own tool is not posted a second time.
func TestCodexReplyIsNotPostedTwice(t *testing.T) {
	rec := &recorder{}
	a := startAgent(t, rec)
	l := a.ready(rec, `{"sessionId":"sess-1"}`)
	a.turn(rec, l, monoflake.IDFromBase62(taskReplyID).Int64(), "sess-1", "end_turn", func() {
		a.update("sess-1", codexCall("c1", "agentrq-workspace: task", `{"server":"agentrq-workspace","tool":"task","arguments":{"action":"reply","payload":{"taskId":"`+taskReplyID+`","text":"Sent."}}}`, codexMark))
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawInput":{"server":"agentrq-workspace","tool":"task","arguments":{"action":"reply","payload":{"taskId":"`+taskReplyID+`","text":"Sent."}}},"_meta":`+codexMark+`}`)
		a.chunk("sess-1", "agent_message_chunk", "Sent.")
	})
	rec.read(func() {
		if len(rec.replies) != 0 {
			t.Errorf("posted %q again", rec.replies)
		}
	})
}
