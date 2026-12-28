// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

type err string

func (e err) Error() string { return string(e) }

// errTaskTouched rolls back BlockUntouchedTask.
const errTaskTouched err = "the task is not to be blocked"

// ResumeIfBlocked, named among UpdateTask's columns, puts a task of the
// agent's that is blocked back to ongoing.
const ResumeIfBlocked = "ResumeIfBlocked"

// RestartIfOngoing, named among UpdateTask's columns, puts a task the agent is
// on back to not started.
const RestartIfOngoing = "RestartIfOngoing"
