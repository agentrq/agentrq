// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

// Session is the agent session a task last ran on: enough for the same agent
// to take the conversation up again, and to put it back on the model and
// reasoning level the task was using.
type Session struct {
	Agent     string
	SessionID string
	Model     string
	Effort    string
}

// Choice is the model and reasoning level a task was created to run on, ""
// for no choice of one.
type Choice struct {
	Model  string
	Effort string
	Mode   string
}

// The states a task's session reports while it is being taken up again: by a
// restore after a reconnect, or by a restart onto a new model or level.
const (
	SessionResuming = "resuming"
	SessionReady    = "ready"
)
