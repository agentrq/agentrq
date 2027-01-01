// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import "context"

// Link is an agent attached to this workspace by a connection this
// process holds natively — a live ACP connection — rather than by an MCP
// session. The workspace server treats it as one more session: it is handed
// pushes, stops, verdicts, model and reasoning-level changes, and whatever it
// reports is keyed by ID exactly as an MCP session's reports are.
//
// Every method must return promptly. They are called from request handlers and
// from the poller, never from the link's own goroutines.
type Link interface {
	// ID keys the link's per-session state. It never collides with an MCP
	// session id: links are "acp1:<connection>" or "acp2:<connection>".
	ID() string
	// DeliverTask hands the agent a message for a task, with the files it
	// carries.
	DeliverTask(ctx context.Context, taskID int64, content string, attachments ...Attachment)
	// CancelTask stops the task's turn, reporting whether the link had one
	// running or waiting.
	CancelTask(ctx context.Context, taskID int64) bool
	// CancelTurn stops the task's running turn alone, reporting whether
	// there was one: what is queued behind it goes next, in its order.
	CancelTurn(ctx context.Context, taskID int64) bool
	// ReleaseTask forgets the session the link holds for the task, which
	// went to another agent: handed back, it starts afresh.
	ReleaseTask(ctx context.Context, taskID int64)
	// DeliverVerdict answers a permission request the link raised; false when
	// it waits on none, or on another call under p's id.
	DeliverVerdict(ctx context.Context, p PermissionRequest, behavior string) bool
	// SetModel switches the model of one of the link's ACP sessions.
	SetModel(ctx context.Context, acpSessionID, configID, modelID string) bool
	// SetEffort switches the reasoning level of one of the link's ACP sessions.
	SetEffort(ctx context.Context, acpSessionID, configID, effort string) bool
	// SetMode switches the mode of one of the link's ACP sessions.
	SetMode(ctx context.Context, acpSessionID, modeID string) bool
	// Dispatch says whether the link already holds a session for the task,
	// and how many more turns it could start right now: 1 when it is idle,
	// else 0, since a link runs one turn at a time.
	Dispatch(taskID int64) (owns bool, free int)
	// Holds says whether the link has a turn for the task queued or
	// running: the task is in the agent's hands, even before it is ongoing.
	Holds(taskID int64) bool
	// Tasks lists the tasks the link has a turn queued or running for.
	Tasks() []int64
	// Token is the workspace token the link's bridge presented, which its
	// agent is handed for the workspace's tools. An MCP stream opened with it
	// is that agent fetching its tools, never another agent.
	Token() string
}

// Attachment is a file a message carries, named by the public link anyone can
// read it at: the agent fetches it, so the file itself never travels with the
// push.
type Attachment struct {
	Name     string
	MimeType string
	URL      string
}

// SessionHeader names, on every request of an agent's connection for the
// workspace's tools, the session of a link it was handed to: a token can be
// several agents'. An agent may send one session's name from all of them, so
// the name alone does not say which session calls.
const SessionHeader = "X-AgentRQ-Session"
