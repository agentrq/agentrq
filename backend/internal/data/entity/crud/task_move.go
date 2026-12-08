// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"fmt"

	"github.com/mustafaturan/monoflake"
)

type (
	// MoveTaskError is a move the server refuses, with the sentence to show
	// its caller.
	MoveTaskError struct {
		Message string
	}

	// TaskMovedError is a task asked for in a workspace it has left: it is
	// the account's, in WorkspaceID now. It is a not found to every caller
	// that does not look for it.
	TaskMovedError struct {
		WorkspaceID int64
	}
)

func (e *MoveTaskError) Error() string { return e.Message }

func (e *TaskMovedError) Error() string {
	return fmt.Sprintf("the task moved to workspace %s", monoflake.ID(e.WorkspaceID).String())
}

func (e *TaskMovedError) Unwrap() error { return ErrNotFound }
