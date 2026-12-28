// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"context"
	"reflect"
)

// Tool is an MCP tool an add-on adds to a server: a workspace's, through
// Parts.WorkspaceTools, or the account's supervisor's, through
// Parts.SupervisorTools. Like the server's own, it takes an action and that
// action's payload, and help explains it.
type Tool struct {
	// Name is the tool's: lower case letters, starting with one, and no
	// name a server's own tool has.
	Name string
	// Summary is the line help lists the tool with, and Description what
	// the tool tells a client of itself.
	Summary     string
	Description string
	// Title is the tool's short name for a person, as its annotations give
	// it.
	Title string
	// Overwrites is whether an action may replace or delete what exists; a
	// tool whose every action Reads is read-only either way.
	Overwrites bool
	Actions    []ToolAction
	// Setup is the line the supervisor's setup page lists the tool with;
	// a workspace's tool has none.
	Setup string
	// Reference is markdown, served beside the server's built-in skill as
	// references/<Name>.md, which an agent reads before using the tool.
	Reference string
}

// ToolAction is one of a tool's actions. Make one with NewToolAction.
type ToolAction struct {
	Name    string
	Summary string
	// Details is what help adds below the summary.
	Details string
	// Example is a payload, as JSON, that help prints as a call.
	Example string
	// Reads is true for an action that changes nothing, the only kind a
	// read-only connection may run.
	Reads bool
	// OwnAccountOnly is true for an action an agent may run only where its
	// token has the rights of the account's own person: not one made for a
	// member, and nobody else able to work in the account. The server refuses
	// the others before the action runs, as a route refuses a person while
	// Host.PersonID is not Host.AccountID.
	OwnAccountOnly bool

	payload reflect.Type
	run     func(ctx context.Context, call ToolCall, payload any) (string, error)
}

// NewToolAction is an action whose payload decodes into T: a struct whose
// fields' json tags name the payload's fields, and whose jsonschema tags
// describe them, as the server's own tools' do.
func NewToolAction[T any](name, summary string, run func(ctx context.Context, call ToolCall, p T) (string, error)) ToolAction {
	return ToolAction{Name: name, Summary: summary, payload: reflect.TypeFor[T](),
		run: func(ctx context.Context, call ToolCall, p any) (string, error) { return run(ctx, call, p.(T)) }}
}

// Payload is the type an action's payload decodes into.
func (a ToolAction) Payload() reflect.Type { return a.payload }

// Run runs the action on a decoded payload, a value of Payload's type.
func (a ToolAction) Run(ctx context.Context, call ToolCall, payload any) (string, error) {
	return a.run(ctx, call, payload)
}

// ToolCall is a call of an add-on's tool. The server counts it and sets
// its ctx as the change of the agent calling, which CallerOf reads, before
// the action runs. An action answers text, or an error the agent is told.
type ToolCall struct {
	// UserID is the account the server serves.
	UserID int64
	// MemberID is who the calling agent's token was made for, when that is
	// not the account itself; 0 then. It does not say what the agent may do:
	// an action a member may not run says OwnAccountOnly.
	MemberID int64
	// WorkspaceID is the server's workspace; the supervisor's own, or 0
	// when the account has none, for a supervisor tool.
	WorkspaceID int64
	// ContentID is the workspace whose shares and files WorkspaceID uses:
	// its parent, for a fork; WorkspaceID otherwise.
	ContentID int64
	// TaskID is the task the calling session works on; 0 when none.
	TaskID int64
	// OwnAccount answers nil when the call may do what only the account's own
	// person may, and else an error for the agent, as an OwnAccountOnly action
	// is refused with: for an action that is theirs alone for some payloads.
	// It reads the database, so ask before a transaction. It is nil only in a
	// call a test makes.
	OwnAccount func(ctx context.Context) error
}

// WorkspaceGet is an add-on's part in what a workspace's get action answers.
type WorkspaceGet struct {
	// Summary is added to the action's summary, as help lists it.
	Summary string
	// Text is appended to its answer.
	Text func(ctx context.Context, call ToolCall) (string, error)
}
