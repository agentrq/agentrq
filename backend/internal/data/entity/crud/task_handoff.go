// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
)

type (
	// HandOffTaskRequest hands a task to another agent, to run on Model at
	// Effort, with Text, if any, for it to read first.
	HandOffTaskRequest struct {
		WorkspaceID int64
		TaskID      int64
		UserID      string
		Agent       string
		Model       string
		Effort      string
		Text        string
	}

	HandOffTaskResponse struct {
		Task Task
		// LeftTurn is the turn that was marked as running on the task, nil for none.
		LeftTurn *agentlink.CutTurn
	}

	// HandOffError is a handoff the server refuses, with the sentence to
	// show its caller.
	HandOffError struct {
		Message string
		// Conflict is a task its agent already has.
		Conflict bool
	}
)

func (e *HandOffError) Error() string { return e.Message }
