// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/mustafaturan/monoflake"
)

// rows is what the engine recorded: the rows and the status changes after.
func (r *recorder) rows() ([]recordedCall, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedCall(nil), r.toolCalls...), append([]string(nil), r.callStatus...)
}

func TestToolCallRows(t *testing.T) {
	ctx := context.Background()
	request := string(fixture(t, "session_request_permission.request.json")) // asks about call-2

	t.Run("a call run without asking is recorded once it runs, and its row follows it", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read a.go","kind":"read","status":"pending","rawInput":{"path":"a.go"}}`)
		a.sync(l)
		if calls, _ := rec.rows(); len(calls) != 0 {
			t.Fatalf("a pending call was recorded %+v, want nothing until it runs", calls)
		}
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
		a.sync(l)
		calls, statuses := rec.rows()
		want := []recordedCall{{42, 100, agentlink.ToolCall{ToolName: "Read", Description: "Read a.go", InputPreview: `{"path":"a.go"}`, Status: "running", ID: "c1"}}}
		if !slices.Equal(calls, want) {
			t.Fatalf("the rows recorded were %+v, want %+v", calls, want)
		}
		if want := []string{"100|completed"}; !slices.Equal(statuses, want) {
			t.Fatalf("the row's statuses were %q, want %q", statuses, want)
		}
	})

	t.Run("a call first reported finished is recorded as it ended, named as its card would be", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","name":"grep","status":"failed"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","status":"completed"}`)
		a.sync(l)
		calls, statuses := rec.rows()
		want := []recordedCall{
			{42, 100, agentlink.ToolCall{ToolName: "grep", Description: "grep", InputPreview: "{}", Status: "failed", ID: "c1"}},
			{42, 101, agentlink.ToolCall{ToolName: "Unknown Tool", Description: "Unknown Tool", InputPreview: "{}", Status: "completed", ID: "c2"}},
		}
		if !slices.Equal(calls, want) || len(statuses) != 0 {
			t.Fatalf("the rows were %+v then %q, want %+v and no status change", calls, statuses, want)
		}
	})

	t.Run("a call asked about gets its row before the request, which owns it from then on", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Bash","status":"pending","rawInput":{"cmd":"ls"}}`)
		a.request(5, methodRequestPermission, request)
		p := rec.permissionRequests(t, 1)[0]
		if p.ToolCallRowID != 100 {
			t.Fatalf("the request named row %d, want the row recorded for it, 100", p.ToolCallRowID)
		}
		if !l.DeliverVerdict(ctx, p, "allow") {
			t.Fatal("the verdict for the waiting call was refused")
		}
		a.answerTo(5)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"completed"}`)
		a.sync(l)
		calls, statuses := rec.rows()
		want := []recordedCall{{42, 100, agentlink.ToolCall{ToolName: "Bash", Description: "Bash", InputPreview: `{"cmd":"ls"}`, Status: "pending", ID: "call-2"}}}
		if !slices.Equal(calls, want) || len(statuses) != 0 {
			t.Fatalf("the engine recorded %+v then %q, want %+v and the verdict kept", calls, statuses, want)
		}
	})

	t.Run("an allowed call that fails moves its row to failed, with what it said", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		p := rec.permissionRequests(t, 1)[0]
		l.DeliverVerdict(ctx, p, "allow")
		a.answerTo(5)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Bash","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"failed","content":[{"type":"content","content":{"type":"text","text":"exit status 1"}}]}`)
		a.sync(l)
		if _, statuses := rec.rows(); !slices.Equal(statuses, []string{"100|failed|exit status 1"}) {
			t.Fatalf("the row's statuses were %q, want it failed with the agent's words", statuses)
		}
	})

	t.Run("a denied call that fails keeps its verdict", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.request(5, methodRequestPermission, request)
		p := rec.permissionRequests(t, 1)[0]
		l.DeliverVerdict(ctx, p, "deny")
		a.answerTo(5)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"failed","rawOutput":"the user refused"}`)
		a.sync(l)
		if _, statuses := rec.rows(); len(statuses) != 0 {
			t.Fatalf("the row's statuses were %q, want the denial kept", statuses)
		}
	})

	t.Run("a call run without asking that fails keeps what it said", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed","rawOutput":{"error":"no such file"}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"Grep","status":"failed","rawOutput":"bad pattern"}`)
		a.sync(l)
		calls, statuses := rec.rows()
		if len(calls) != 2 || calls[1].call.Output != "bad pattern" || calls[1].call.Status != "failed" {
			t.Fatalf("the rows were %+v, want Grep recorded failed with its words", calls)
		}
		if want := []string{`100|failed|{"error":"no such file"}`}; !slices.Equal(statuses, want) {
			t.Fatalf("the row's statuses were %q, want %q", statuses, want)
		}
	})

	t.Run("a call that runs before it asks hands its row to the request", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"call-2","title":"Bash","status":"in_progress","rawInput":{"cmd":"ls"}}`)
		a.request(5, methodRequestPermission, request)
		p := rec.permissionRequests(t, 1)[0]
		if p.ToolCallRowID != 100 {
			t.Fatalf("the request named row %d, want the call's row 100", p.ToolCallRowID)
		}
		l.DeliverVerdict(ctx, p, "allow")
		a.answerTo(5)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"call-2","status":"completed"}`)
		a.sync(l)
		calls, statuses := rec.rows()
		if len(calls) != 1 || len(statuses) != 0 {
			t.Fatalf("the engine recorded %+v then %q, want one row and its verdict kept", calls, statuses)
		}
	})

	t.Run("a call Cursor states in its input is named by server and tool, and the workspace's own is not recorded", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"agentrq-workspace","status":"in_progress","rawInput":{"providerIdentifier":"agentrq-workspace","toolName":"task","args":{"action":"get"}}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"github","status":"in_progress","rawInput":{"providerIdentifier":"github","toolName":"create_issue"}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c4","title":"MCP","rawInput":{"providerIdentifier":"github","toolName":"list","args":{"b":2}}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c4","title":"github-list: list","status":"in_progress"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c3","title":"Named","name":"own_name","status":"in_progress","rawInput":{"providerIdentifier":"github","toolName":"list","args":{"a":1}}}`)
		a.sync(l)
		calls, _ := rec.rows()
		want := []recordedCall{
			{42, 100, agentlink.ToolCall{ToolName: "mcp__github__create_issue", Description: "github", InputPreview: "{}", Status: "running", ID: "c2"}},
			{42, 101, agentlink.ToolCall{ToolName: "mcp__github__list", Description: "github-list: list", InputPreview: `{"b":2}`, Status: "running", ID: "c4"}},
			{42, 102, agentlink.ToolCall{ToolName: "own_name", Description: "Named", InputPreview: `{"providerIdentifier":"github","toolName":"list","args":{"a":1}}`, Status: "running", ID: "c3"}},
		}
		if !slices.Equal(calls, want) {
			t.Fatalf("the rows were %+v, want %+v", calls, want)
		}
	})

	t.Run("the supervisor's account-wide tools are not recorded, and its reply through them is not posted twice", func(t *testing.T) {
		rec := &recorder{super: true}
		a := startAgent(t, rec)
		l := a.ready(rec, `{"sessionId":"sess-1"}`)
		task := monoflake.IDFromBase62(taskReplyID).Int64()
		a.turn(rec, l, task, "sess-1", "end_turn", func() {
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"agentrq_help","status":"completed","rawInput":{"action":"task.create"}}`)
			a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"agentrq_task","status":"completed","rawInput":{"action":"reply","payload":{"workspaceId":"x","taskId":"`+taskReplyID+`","text":"Both done."}}}`)
			a.chunk("sess-1", "agent_message_chunk", "Both done.")
		})
		rec.read(func() {
			if len(rec.toolCalls) != 0 || len(rec.replies) != 0 {
				t.Fatalf("the engine recorded %+v and replied %q, want neither", rec.toolCalls, rec.replies)
			}
		})
	})

	t.Run("a call named in its _meta is named so, and the workspace's own is not recorded", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"{\"action\":\"get\"}","kind":"other","status":"in_progress","rawInput":{"action":"get"},"_meta":{"toolName":"mcp__agentrq-workspace__task"}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"task","status":"in_progress","rawInput":{"action":"get"},"_meta":{"goose":{"toolCall":{"toolName":"agentrq-workspace__task","extensionName":"agentrq-workspace"}}}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c3","title":"shell · ls -la","status":"in_progress","rawInput":{"command":"ls -la"},"_meta":{"goose":{"toolCall":{"toolName":"shell","extensionName":"developer"}}}}`)
		a.sync(l)
		calls, _ := rec.rows()
		want := []recordedCall{{42, 100, agentlink.ToolCall{ToolName: "shell", Description: "shell · ls -la", InputPreview: `{"command":"ls -la"}`, Status: "running", ID: "c3"}}}
		if !slices.Equal(calls, want) {
			t.Fatalf("the rows were %+v, want %+v", calls, want)
		}
	})

	t.Run("the workspace's own tools and an idle session's calls are not recorded", func(t *testing.T) {
		rec, a, l := midTurn(t, agentOpts{})
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"mcp__agentrq-workspace__task","status":"in_progress","rawInput":{"action":"get"}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call","toolCallId":"c2","title":"Replying to task","name":"mcp__agentrq-workspace__task","status":"in_progress","rawInput":{"action":"reply"}}`)
		a.update("sess-1", `{"sessionUpdate":"tool_call_update","toolCallId":"c2","status":"completed"}`)
		a.sync(l)

		idle := &recorder{}
		b := startAgent(t, idle)
		il := b.ready(idle, `{"sessionId":"idle-1"}`)
		b.update("idle-1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Read","status":"in_progress"}`)
		b.sync(il)
		for _, r := range []*recorder{rec, idle} {
			if calls, statuses := r.rows(); len(calls) != 0 || len(statuses) != 0 {
				t.Fatalf("the engine recorded %+v then %q, want nothing", calls, statuses)
			}
		}
	})
}

func TestOutputOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		call toolCall
		want string
	}{
		{"text content, joined, before the raw output", toolCall{rawOutput: json.RawMessage(`"ignored"`), content: []toolContent{
			{Type: "content", Content: contentBlock{Type: "text", Text: "first"}},
			{Type: "content", Content: contentBlock{Type: "text", Text: "  "}},
			{Type: "diff", Path: "a.go", NewText: "x"},
			{Type: "content", Content: contentBlock{Type: "image"}},
			{Type: "terminal", TerminalID: "t1"},
			{Type: "content", Content: contentBlock{Type: "text", Text: "second"}},
		}}, "first\nsecond"},
		{"a raw output string", toolCall{rawOutput: json.RawMessage(`"boom"`)}, "boom"},
		{"a raw output object without text, as it came", toolCall{rawOutput: json.RawMessage(`{"code":2,"output":7}`)}, `{"code":2,"output":7}`},
		{"a command's output object, by its text", toolCall{rawOutput: json.RawMessage(
			`{"commandLine":"npm test","workingDir":"/w","exitCode":0,"combinedOutput":"> node --test\n✔ 3 pass\n"}`)}, "> node --test\n✔ 3 pass\n"},
		{"an empty text field passed over", toolCall{rawOutput: json.RawMessage(`{"stdout":" ","stderr":"no such file"}`)}, "no such file"},
		{"a raw output array, as it came", toolCall{rawOutput: json.RawMessage(`["a"]`)}, `["a"]`},
		{"a null raw output", toolCall{rawOutput: json.RawMessage(`null`)}, ""},
		{"a terminal with nothing else", toolCall{content: []toolContent{{Type: "terminal", TerminalID: "t1"}}}, terminalOutput},
		{"a terminal beside raw output", toolCall{rawOutput: json.RawMessage(`"exit 0"`), content: []toolContent{{Type: "terminal"}}}, "exit 0"},
		{"nothing at all", toolCall{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := outputOf(tc.call); got != tc.want {
				t.Errorf("outputOf = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		limit int
		lines bool
		want  string
	}{
		{"within the cap, unchanged", "abc", 3, false, "abc"},
		{"past it, at a whole character", "aé", 2, false, "a\n[truncated]"},
		{"past it, at a whole line", "one\ntwo\nthree\n", 10, true, "one\ntwo\n\n[truncated]"},
		{"a first line past the cap is cut in it", "abcdef\n", 3, true, "abc\n[truncated]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clip(tc.text, tc.limit, tc.lines); got != tc.want {
				t.Errorf("clip = %q, want %q", got, tc.want)
			}
		})
	}
}

// A row is named by the agent's tool name, else the call's kind, else a
// one-word title; a title that is a whole command is no name.
func TestToolNameOf(t *testing.T) {
	cases := []struct{ name, kind, title, want string }{
		{"Bash", "execute", "ls -la", "Bash"},
		{"", "execute", "python3 - <<'PY'\nprint(1)\nPY", "Execute"},
		{"", "switch_mode", "Plan", "Switch Mode"},
		{"", "other", "mcp__agentrq__task", "mcp__agentrq__task"},
		{"", "", "grep -rn foo .", "Unknown Tool"},
		{"", "", "agentrq-workspace-help: help", "agentrq-workspace-help"},
		{"", "", "Note: run it", "Unknown Tool"},
		{"", "other", "@github/create_issue", "mcp__github__create_issue"},
		{"", "other", "mcp_github.create_issue", "mcp__github__create_issue"},
		{"", "made_up", "", "Unknown Tool"},
	}
	for _, c := range cases {
		if got := toolNameOf(c.name, c.kind, c.title); got != c.want {
			t.Errorf("toolNameOf(%q, %q, %q) = %q, want %q", c.name, c.kind, c.title, got, c.want)
		}
	}
}
