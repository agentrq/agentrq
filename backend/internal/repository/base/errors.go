// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import "github.com/agentrq/agentrq/backend/internal/data/dataerr"

type err string

func (e err) Error() string { return string(e) }

// ErrTaskPaused is any change of a paused task's status but StartPausedTasks'.
const ErrTaskPaused = dataerr.ErrTaskPaused

// errTaskTouched rolls back BlockUntouchedTask.
const errTaskTouched err = "the task is not to be blocked"

// ResumeIfBlocked, named among UpdateTask's columns, puts a task of the
// agent's that is blocked back to ongoing.
const ResumeIfBlocked = "ResumeIfBlocked"

// RestartIfOngoing, named among UpdateTask's columns, puts a task the agent is
// on back to not started.
const RestartIfOngoing = "RestartIfOngoing"
