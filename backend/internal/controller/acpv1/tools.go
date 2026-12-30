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
func (e *engineV1) ownTool(call toolCall) (string, bool) {
	if notOurs(call) {
		return "", false
	}
	title, name := call.title, call.name
	if !call.statesInput() {
		title = ""
	}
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
	// attributedCall is <tool> (<server> MCP Server), and what may follow it.
	attributedCall = regexp.MustCompile(`(?is)^\s*([A-Za-z0-9_]+)\s*\(\s*([^()\s]+)\s+MCP(?:\s+Server)?\s*\)\s*(:.*)?$`)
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
	separated       = regexp.MustCompile(`.[._-]$`)
	nameSeparator   = regexp.MustCompile(`__|[._-]`)
	replyTool       = regexp.MustCompile(`(^|[._-])reply$`)
	taskTool        = regexp.MustCompile(`(^|[._-])task$`)
)

// foreignInputs are inputs, in lower case, that no tool of ours takes: a
// command, or a sub-agent's instructions.
var foreignInputs = []string{"command", "commands", "commandline", "cmd", "script", "prompt"}

// notOurs reports a call whose input is none of our tools', whatever its title
// says: many agents title a call with its command, or with the model's words
// for it.
func notOurs(call toolCall) bool {
	var in map[string]json.RawMessage
	if json.Unmarshal(call.input, &in) == nil {
		for key := range in {
			if slices.Contains(foreignInputs, strings.ToLower(key)) {
				return true
			}
		}
	}
	m := attributedCall.FindStringSubmatch(call.title)
	return call.kind == "execute" && m != nil && m[3] != ""
}

// workspaceTool reports which of the workspace's own tools a call is, if it
// is one. Both halves must check out: a server named exactly one of servers,
// and a tool the workspace actually offers. name is the call's structured name,
// and is final: agents have tools called task too, and a title may be the
// model's words.
func workspaceTool(title, name string, servers []string, offered map[string]struct{}) (tool string, ok bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return namedWorkspaceTool(title, servers, offered)
	}
	if tool, ok = namedWorkspaceTool(name, servers, offered); ok {
		return tool, true
	}
	// Two forms only a name has: as a title, the second is a path.
	for _, s := range servers {
		for _, prefix := range []string{"mcp_" + s + "_", s + "/"} {
			if tool, found := strings.CutPrefix(name, prefix); found {
				if _, ok = offered[tool]; ok {
					return tool, true
				}
			}
		}
	}
	return "", false
}

// namedWorkspaceTool reads a call named by server and tool.
func namedWorkspaceTool(title string, servers []string, offered map[string]struct{}) (tool string, ok bool) {
	// A title that names its two halves outright is read as it is written.
	read := func(server, tool string) (string, bool) {
		if _, ok := offered[tool]; ok && slices.Contains(servers, server) {
			return tool, true
		}
		return "", false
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
			if tool, ok := read(trimmed[:loc[0]], trimmed[loc[1]:]); ok {
				return tool, true
			}
		}
	}
	return "", false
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
	named := in.Provider + "-" + in.Tool
	if title != in.Provider && title != named && title != named+": "+in.Tool {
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
// titles an MCP call, as its "<server>-<tool>" part. Nothing but the tool may
// follow: a command can begin the same way.
func titledCall(title string) (string, bool) {
	head, tool, _ := strings.Cut(title, ": ")
	server, found := strings.CutSuffix(head, tool)
	return head, found && tool != "" && bareTitle.MatchString(head) && separated.MatchString(server)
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
