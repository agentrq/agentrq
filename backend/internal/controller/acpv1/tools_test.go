// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceTool(t *testing.T) {
	offered := map[string]struct{}{"reply": {}, "saveMemory": {}, "updateTaskStatus": {}, "task": {}}
	servers := []string{"agentrq-workspace", "agentrq-AbCdEfGhIjK"}
	cases := []struct {
		name, title, callName, tool string
		ok                          bool
	}{
		{"a call attributed to the workspace server is ours", "saveMemory (agentrq-workspace MCP Server)", "", "saveMemory", true},
		{"a double-underscore qualified call is ours", "mcp__agentrq-workspace__reply", "", "reply", true},
		{"a dotted qualified call is ours", "mcp.agentrq-workspace.updateTaskStatus", "", "updateTaskStatus", true},
		{"a dashed qualified call is ours", "mcp-agentrq-workspace-task", "", "task", true},
		{"a bare server_tool title is split both ways and checked", "agentrq-workspace_updateTaskStatus", "", "updateTaskStatus", true},
		{"a Cursor server-tool: tool title is ours", "agentrq-workspace-task: task", "", "task", true},
		{"a Cursor title for the workspace's agentrq-<id> server is ours", "agentrq-AbCdEfGhIjK-reply: reply", "", "reply", true},
		{"a Cursor title for another server is not ours", "agentrq-evil-task: task", "", "", false},
		{"a Kiro @server/tool title is ours", "@agentrq-workspace/task", "", "task", true},
		{"a Kiro title for the workspace's agentrq-<id> server is ours", "@agentrq-AbCdEfGhIjK/reply", "", "reply", true},
		{"a Kiro title for another server is not ours", "@agentrq-evil/task", "", "", false},
		{"a Kiro title for a tool not offered is not ours", "@agentrq-workspace/rm_rf", "", "", false},
		{"a command naming a Kiro title is not one", "cat @agentrq-workspace/task", "", "", false},
		{"a Mistral Vibe mcp_<server>.<tool> title is ours", "mcp_agentrq_workspace.task", "", "task", true},
		{"a Vibe title for the workspace's agentrq-<id> server is ours", "mcp_agentrq_AbCdEfGhIjK.reply", "", "reply", true},
		{"a Vibe title for another server is not ours", "mcp_agentrq_evil.task", "", "", false},
		{"a Vibe title for a tool not offered is not ours", "mcp_agentrq_workspace.rm_rf", "", "", false},
		{"a Cursor title for a tool not offered is not ours", "agentrq-workspace-rm_rf: rm_rf", "", "", false},
		{"a command with a colon is not a Cursor title", "echo agentrq-workspace-task: task", "", "", false},
		{"a human-readable title with a programmatic workspace tool name is ours", "Replying to task", "mcp__agentrq-workspace__task", "task", true},
		{"a structured workspace tool name wins over an agentrq id in the title", "Replying in agentrq-AbCdEfGhIjK", "mcp__agentrq-workspace__task", "task", true},
		{"an agent's own tool that shares a name with ours is not ours, whatever its title", "task (agentrq-workspace MCP Server)", "task", "", false},
		{"a non-workspace tool name cannot spoof a workspace tool through its title", "mcp__agentrq-workspace__task", "bash", "", false},
		{"an attributed call with trailing text is read by server and tool", "task (agentrq-workspace MCP Server): reply to task 42", "", "task", true},
		{"a structured mcp_<server>_<tool> name is ours", "Replying to task", "mcp_agentrq-workspace_task", "task", true},
		{"a structured mcp_<server>_<tool> name for a tool not offered is not ours", "mcp__agentrq-workspace__task", "mcp_agentrq-workspace_rm_rf", "", false},
		{"a slashed structured name is ours", "Replying to task", "agentrq-workspace/task", "task", true},
		{"a slashed title is a path", "agentrq-workspace/task", "", "", false},
		{"a structured name in an unknown form is final", "mcp__agentrq-workspace__task", "mcp__agentrq-evil__do-it", "", false},
		{"a structured name naming another server is final", "task (agentrq-workspace MCP Server)", "mcp__filesystem__task", "", false},
		{"a structured name for a tool not offered is not ours", "Run command", "mcp__agentrq-workspace__rm_rf", "", false},
		{"a structured name mentioning agentrq is never matched loosely", "Run command", "cat /tmp/agentrq-abcdefghijk/x", "", false},
		{"a lookalike server offering a workspace tool's name is not ours", "mcp__agentrq-evil__task", "", "", false},
		{"a lookalike structured name is not ours", "Run command", "mcp__agentrq-evil__task", "", false},
		{"a server differing only in case is not ours", "mcp__AgentRQ-Workspace__task", "", "", false},
		{"the workspace's own agentrq-<id> server is ours", "mcp__agentrq-AbCdEfGhIjK__task", "", "task", true},
		{"the workspace's own agentrq-<id> server is ours when attributed", "task (agentrq-AbCdEfGhIjK MCP Server)", "", "task", true},
		{"the workspace's own agentrq-<id> structured name is ours", "Replying to task", "mcp__agentrq-AbCdEfGhIjK__task", "task", true},
		{"another workspace's agentrq-<id> server is not ours", "mcp__agentrq-ZyXwVuTsRqP__task", "", "", false},
		{"another workspace's agentrq-<id> structured name is final", "mcp__agentrq-workspace__task", "mcp__agentrq-ZyXwVuTsRqP__task", "", false},
		{"a bare agentrq server is not ours", "reply (agentrq MCP tool)", "", "", false},
		{"a tool and an agentrq id is not ours", "reply agentrq-AbCdEfGhIjK", "", "", false},
		{"a tool and a bracketed agentrq id is not ours", "reply (agentrq-AbCdEfGhIjK)", "", "", false},
		{"a shell command starting with an offered tool's name is not ours", "reply agentrq-AbCdEfGhIjK; rm -rf ~", "", "", false},
		{"a SQL injection payload with an agentrq id embedded is not ours", "sqlite3 \"'; DROP TABLE tasks; --\" agentrq-AbCdEfGhIjK", "", "", false},
		{"a tool the workspace does not offer is not ours", "mcp__agentrq-workspace__rm_rf", "", "", false},
		{"an attributed call to another server is not ours", "reply (filesystem MCP Server)", "", "", false},
		{"a server not named like AgentRQ's is not ours", "mcp__notagentrq__reply", "", "", false},
		{"a plain tool name is not ours", "write_file", "", "", false},
		{"a path is not a call", "cat /home/me/agentrq-workspace/reply", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tool, ok := workspaceTool(c.title, c.callName, servers, offered)
			if tool != c.tool || ok != c.ok {
				t.Errorf("workspaceTool(%q, %q) was (%q, %v), want (%q, %v)", c.title, c.callName, tool, ok, c.tool, c.ok)
			}
		})
	}
}

func TestAgentReply(t *testing.T) {
	cases := []struct {
		name, tool, input, task, text string
		ok                            bool
	}{
		{"the old reply tool carries chatId and text", "reply", `{"chatId":"0kA","text":"Done."}`, "0kA", "Done.", true},
		{"the task tool's reply carries its payload", "task", `{"action":"reply","payload":{"taskId":"0kB","text":"Hi"}}`, "0kB", "Hi", true},
		{"a reply with a ui card is still a reply, by its text", "task", `{"action":"reply","payload":{"taskId":"0kD","text":"Card","ui":[{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"c"}}]}}`, "0kD", "Card", true},
		{"the task tool's flat reply carries taskId and text", "task", `{"action":"reply","taskId":"0kC","text":"Yo"}`, "0kC", "Yo", true},
		{"a payload with no taskId is no reply", "task", `{"action":"reply","payload":{"text":"Hi"}}`, "", "", false},
		{"another action of the task tool is no reply", "task", `{"action":"get","taskId":"0kC"}`, "", "", false},
		{"a reply with no chatId is no reply", "reply", `{"text":"x"}`, "", "", false},
		{"input that is not an object is no reply", "reply", `"x"`, "", "", false},
		{"another tool is no reply", "memory", `{"chatId":"0kA","text":"x"}`, "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task, text, ok := agentReply(c.tool, []byte(c.input))
			if task != c.task || text != c.text || ok != c.ok {
				t.Errorf("agentReply(%q, %s) was (%q, %q, %v), want (%q, %q, %v)", c.tool, c.input, task, text, ok, c.task, c.text, c.ok)
			}
		})
	}
}

func TestProviderCall(t *testing.T) {
	const issue = `{"providerIdentifier":"github","toolName":"create_issue","args":{"t":1}}`
	for _, c := range []struct {
		name, title, raw, call, args string
		ok                           bool
	}{
		{"a stated call", "github", issue, "mcp__github__create_issue", `{"t":1}`, true},
		{"titled by server and tool", "github-create_issue: create_issue", issue, "mcp__github__create_issue", `{"t":1}`, true},
		{"titled after a server with a space", "My Server-list: list", `{"providerIdentifier":"My Server","toolName":"list"}`, "mcp__My Server__list", `{}`, true},
		{"no args", "github", `{"providerIdentifier":"github","toolName":"list"}`, "mcp__github__list", `{}`, true},
		{"titled as another server's", "gitlab", issue, "", "", false},
		{"titled as another tool of the server's", "github-delete_repo: delete_repo", issue, "", "", false},
		{"no title", "", issue, "", "", false},
		{"no server", "", `{"toolName":"list"}`, "", "", false},
		{"an ordinary input", "a.go", `{"path":"a.go"}`, "", "", false},
		{"not an object", "x", `"x"`, "", "", false},
	} {
		call, args, ok := providerCall(c.title, json.RawMessage(c.raw))
		if call != c.call || string(args) != c.args || ok != c.ok {
			t.Errorf("%s: (%q, %s, %v), want (%q, %s, %v)", c.name, call, args, ok, c.call, c.args, c.ok)
		}
	}
}

func TestAccountServerTitles(t *testing.T) {
	servers := []string{accountServerName}
	for _, c := range []struct {
		title, tool string
		ok          bool
	}{
		{"agentrq_task", "task", true},
		{"agentrq_help", "help", true},
		{"mcp__agentrq__pano", "pano", true},
		{"@agentrq/workspace", "workspace", true},
		{"agentrq-workspace_task", "", false},
		{"agentrq-evil_task", "", false},
		{"agentrq_rm_rf", "", false},
		{"mcp__agentrq-workspace__task", "", false},
	} {
		if tool, ok := workspaceTool(c.title, "", servers, AccountTools); tool != c.tool || ok != c.ok {
			t.Errorf("%q was (%q, %v), want (%q, %v)", c.title, tool, ok, c.tool, c.ok)
		}
	}
}

// TestAccountToolsMatchTheServer keeps AccountTools, the account-wide
// server's tools a supervisor's agent runs without asking, equal to the tools
// handler/coremcp registers, read from its source: only package app may
// import an ACP version, so the test cannot live there.
func TestAccountToolsMatchTheServer(t *testing.T) {
	re := regexp.MustCompile(`mcp\.AddTool\(s\.server, &mcp\.Tool\{\s*Name:\s*"([^"]+)"`)
	dir := filepath.Join("..", "..", "handler", "coremcp")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	registered := map[string]struct{}{}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(body), -1) {
			registered[m[1]] = struct{}{}
		}
	}
	if !maps.Equal(registered, AccountTools) {
		t.Fatalf("coremcp registers %v, AccountTools lists %v", slices.Sorted(maps.Keys(registered)), slices.Sorted(maps.Keys(AccountTools)))
	}
}

func TestToolCallUpdateNameFromMeta(t *testing.T) {
	for _, c := range []struct{ name, raw, want string }{
		{"_meta names a call with no name", `{"toolCallId":"c","_meta":{"toolName":"mcp__agentrq-workspace__task"}}`, "mcp__agentrq-workspace__task"},
		{"its own name wins", `{"toolCallId":"c","name":"grep","_meta":{"toolName":"other"}}`, "grep"},
		{"a blank _meta name is none", `{"toolCallId":"c","_meta":{"toolName":"  "}}`, ""},
		{"a _meta of another shape is ignored", `{"toolCallId":"c","_meta":{"toolName":7}}`, ""},
		{"no _meta", `{"toolCallId":"c"}`, ""},
		{"goose's _meta names a call", `{"toolCallId":"c","_meta":{"goose":{"toolCall":{"toolName":"shell","extensionName":"developer"}}}}`, "shell"},
		{"a top-level _meta name comes first", `{"toolCallId":"c","_meta":{"toolName":"read_file","goose":{"toolCall":{"toolName":"shell"}}}}`, "read_file"},
	} {
		var u toolCallUpdate
		if err := json.Unmarshal([]byte(c.raw), &u); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := deref(u.Name); got != c.want || u.ToolCallID != "c" {
			t.Errorf("%s: name %q, id %q; want %q, c", c.name, got, u.ToolCallID, c.want)
		}
	}
	var u toolCallUpdate
	if err := json.Unmarshal([]byte(`{"toolCallId":7}`), &u); err == nil {
		t.Error("an update of the wrong shape decoded without an error")
	}
}
