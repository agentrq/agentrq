// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// mcpServerName is the name the workspace's own MCP server is handed to the
// agent under: the same name agentrqd writes into .mcp.json, so an agent that
// also reads that file sees one server, not two.
const mcpServerName = "agentrq-workspace"

// ownServers are the exact names the workspace's MCP server goes by: the one
// session/new hands the agent, and agentrq-<workspace id>, which older
// .mcp.json files use. A lookalike such as agentrq-evil, another workspace's
// agentrq-<id>, or a title that merely mentions one is some other server.
func (e *engineV1) ownServers() []string {
	return []string{mcpServerName, "agentrq-" + b62(e.c.WorkspaceID())}
}

// accountServerName is the account-wide server, coremcp, which only the
// agents of the supervisor workspace and its forks are handed (agentlaunch
// decides it).
const accountServerName = "agentrq"

// AccountTools are the tools the account-wide server offers. A test in
// handler/coremcp keeps it equal to the tools that server registers.
var AccountTools = map[string]struct{}{
	"workspace": {}, "task": {}, "memory": {}, "skills": {}, "events": {},
	"workflows": {}, "machines": {}, "help": {}, "pano": {},
}

// ownTool reports which of AgentRQ's own tools a call is, if it is one: the
// workspace's, or, in the supervisor workspace and its forks, the account-wide
// server's. Whether this is one of those is a lookup, so only a call to that
// server asks.
func (e *engineV1) ownTool(title, name string) (string, bool) {
	if tool, ok := workspaceTool(title, name, e.ownServers(), e.ws.ToolNames()); ok {
		return tool, true
	}
	tool, ok := workspaceTool(title, name, []string{accountServerName}, AccountTools)
	if !ok || !e.ws.Supervisor(e.ctx) {
		return "", false
	}
	return tool, true
}

var (
	attributedCall = regexp.MustCompile(`(?i)^\s*([A-Za-z0-9_]+)\s*\(\s*([^()\s]+)\s+MCP\b`)
	// RE2 has no back-references, so each separator of the qualified form has
	// its own pattern.
	qualifiedCalls = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^\s*mcp__(.+?)__([A-Za-z0-9_]+)\s*$`),
		regexp.MustCompile(`(?i)^\s*mcp\.(.+?)\.([A-Za-z0-9_]+)\s*$`),
		regexp.MustCompile(`(?i)^\s*mcp-(.+?)-([A-Za-z0-9_]+)\s*$`),
		atCall,
	}
	// atCall is an MCP call as Kiro titles it: @<server>/<tool>.
	atCall = regexp.MustCompile(`^\s*@([^/\s]+)/([A-Za-z0-9_]+)\s*$`)
	// underscoredCall is an MCP call as Mistral Vibe titles it:
	// mcp_<server>.<tool>, the server's hyphens written as underscores.
	underscoredCall = regexp.MustCompile(`^\s*mcp_([A-Za-z0-9_]+)\.([A-Za-z0-9_]+)\s*$`)
	bareTitle       = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	nameSeparator   = regexp.MustCompile(`__|[._-]`)
	replyTool       = regexp.MustCompile(`(^|[._-])reply$`)
	taskTool        = regexp.MustCompile(`(^|[._-])task$`)
)

// workspaceTool reports which of the workspace's own tools a call is, if it
// is one. Both halves must check out: a server named exactly one of servers,
// and a tool the workspace actually offers. name is the call's structured name. A
// name that says nothing of AgentRQ, and is not one of its tools, is final: a
// title cannot make another tool ours.
func workspaceTool(title, name string, servers []string, offered map[string]struct{}) (tool string, ok bool) {
	if name = strings.TrimSpace(name); name != "" {
		tool, ok, named := namedWorkspaceTool(name, servers, offered)
		if ok || named {
			return tool, ok
		}
		_, bareOffered := offered[name]
		if !bareOffered && !strings.Contains(strings.ToLower(name), "agentrq") {
			return "", false
		}
	}
	tool, ok, _ = namedWorkspaceTool(title, servers, offered)
	return tool, ok
}

// namedWorkspaceTool reads a call named by server and tool. named reports a
// title that names its two halves outright: its answer is final.
func namedWorkspaceTool(title string, servers []string, offered map[string]struct{}) (tool string, ok, named bool) {
	ours := func(server, tool string) bool {
		if !slices.Contains(servers, server) {
			return false
		}
		_, offeredTool := offered[tool]
		return offeredTool
	}
	// A title that names its two halves outright is read as it is written.
	read := func(server, tool string) (string, bool, bool) {
		if ours(server, tool) {
			return tool, true, true
		}
		return "", false, true
	}
	if m := attributedCall.FindStringSubmatch(title); m != nil {
		return read(m[2], m[1])
	}
	for _, re := range qualifiedCalls {
		if m := re.FindStringSubmatch(title); m != nil {
			return read(m[1], m[2])
		}
	}
	if m := underscoredCall.FindStringSubmatch(title); m != nil {
		server := m[1]
		for _, s := range servers {
			if strings.ReplaceAll(s, "-", "_") == server {
				server = s
			}
		}
		return read(server, m[2])
	}
	trimmed := strings.TrimSpace(title)
	if head, ok := titledCall(trimmed); ok {
		trimmed = head
	}
	if bareTitle.MatchString(trimmed) {
		for _, loc := range nameSeparator.FindAllStringIndex(trimmed, -1) {
			server, tool := trimmed[:loc[0]], trimmed[loc[1]:]
			if server != "" && tool != "" && ours(server, tool) {
				return tool, true, false
			}
		}
	}
	return "", false, false
}

// providerCall reads an MCP call stated in its input, as Cursor states it:
// {providerIdentifier, toolName, args}, as mcp__<server>__<tool> and its args.
// Many agents send the model's own arguments as the input, so the title must
// name that server too, as Cursor's does: alone, or as "<server>-<tool>".
func providerCall(title string, raw json.RawMessage) (name string, args json.RawMessage, ok bool) {
	var in struct {
		Provider string          `json:"providerIdentifier"`
		Tool     string          `json:"toolName"`
		Args     json.RawMessage `json:"args"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Provider == "" || in.Tool == "" {
		return "", nil, false
	}
	if head, titled := titledCall(title); titled {
		title = head
	}
	if title != in.Provider && title != in.Provider+"-"+in.Tool {
		return "", nil, false
	}
	return mcpCall(in.Provider, in.Tool, in.Args)
}

// markedCall reads the MCP call codex-acp marks in its _meta: the input
// {server, tool, arguments}, titled "<server>: <tool>".
func markedCall(title string, raw json.RawMessage) (name string, args json.RawMessage, ok bool) {
	var in struct {
		Server    string          `json:"server"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Server == "" || in.Tool == "" || title != in.Server+": "+in.Tool {
		return "", nil, false
	}
	return mcpCall(in.Server, in.Tool, in.Arguments)
}

func mcpCall(server, tool string, args json.RawMessage) (string, json.RawMessage, bool) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return "mcp__" + server + "__" + tool, args, true
}

// titledCall reads a title of the form "<server>-<tool>: <tool>", as Cursor
// titles an MCP call, as its "<server>-<tool>" part.
func titledCall(title string) (string, bool) {
	head, _, found := strings.Cut(title, ": ")
	return head, found && bareTitle.MatchString(head) && nameSeparator.MatchString(head)
}

// agentReply reads the task and text of a reply the agent sent through the
// workspace's own tool, in any of its three shapes: the old reply {chatId,
// text}, task {action: "reply", payload: {taskId, text}}, and the flat task
// {action: "reply", taskId, text}.
func agentReply(tool string, rawInput json.RawMessage) (taskID, text string, ok bool) {
	var in struct {
		ChatID  *string         `json:"chatId"`
		TaskID  *string         `json:"taskId"`
		Text    string          `json:"text"`
		Action  string          `json:"action"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(rawInput, &in) != nil {
		return "", "", false
	}
	switch {
	case replyTool.MatchString(tool) && in.ChatID != nil:
		return *in.ChatID, in.Text, true
	case taskTool.MatchString(tool) && in.Action == "reply":
		var nested struct {
			TaskID *string `json:"taskId"`
			Text   string  `json:"text"`
		}
		if lenient(in.Payload, &nested) {
			in.TaskID, in.Text = nested.TaskID, nested.Text
		}
		if in.TaskID != nil {
			return *in.TaskID, in.Text, true
		}
	}
	return "", "", false
}
