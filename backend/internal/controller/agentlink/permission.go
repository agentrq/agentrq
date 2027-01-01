// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

// PermissionRequest is an agent asking to run a tool, which the human allows
// or denies.
type PermissionRequest struct {
	RequestID    string `json:"request_id"`
	TaskID       string `json:"task_id,omitempty"`
	ToolName     string `json:"tool_name"`
	Description  string `json:"description"`
	InputPreview string `json:"input_preview"`
	// ToolCallRowID is the row a link already recorded for this call, which
	// the request takes over instead of recording the call a second time.
	ToolCallRowID int64 `json:"-"`
	// RuleName is what "allow always" rules match and save for the call, when
	// ToolName is too coarse: a native ACP call's ToolName is its kind
	// ("Execute"), and a rule on that would allow every command. Its title
	// goes here instead, so a rule allows only the command it was given for.
	RuleName string `json:"-"`
	// Answered says the call's row has a verdict the call did not act on: one a
	// lost connection may have kept from the agent.
	Answered bool `json:"-"`
	// CallID is the agent's own id for the call, kept on its row.
	CallID string `json:"-"`
	// AnswerID names the answer a link is handed with the request: an agent may
	// use a request's id again, and has the one answer, not the other.
	AnswerID string `json:"-"`
}

// AutoAllowName is the name "allow always" rules match for the request.
func (p PermissionRequest) AutoAllowName() string {
	if p.RuleName != "" {
		return p.RuleName
	}
	return p.ToolName
}

// SameCall reports whether q asks about the very same call. An agent may use a
// request id twice, and a person approves what they read.
func (p PermissionRequest) SameCall(q PermissionRequest) bool {
	return p.ToolName == q.ToolName && p.Description == q.Description && p.InputPreview == q.InputPreview
}

// ToolCall is a tool call an agent ran without asking, recorded so the
// trajectory lists it beside the ones it asked about.
type ToolCall struct {
	ToolName     string
	Description  string
	InputPreview string
	Status       string
	Output       string // what a failed call said
	ID           string // the agent's own id for it
}

// ToolActivity is what a recorded tool call shows as it runs and when it
// ends: streamed to the pages open on its task, never stored.
type ToolActivity struct {
	Kind      string // read, edit, execute, ...: the agent's kind of call
	Status    string // running, completed or failed
	Locations []Location
	Output    string // what the call said so far
	// Diff is the unified diff of the files the call changed, and its counts.
	Diff           string
	Added, Removed int
}

// Location is a file a tool call touches, and the line when it names one.
type Location struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}
