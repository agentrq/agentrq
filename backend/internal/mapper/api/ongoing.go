// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

// FromOngoingTaskErrorToToolText is the refusal for a supervisor, who names a
// task by its id. It starts with the plain refusal, as a tool has no code.
func FromOngoingTaskErrorToToolText(e *entity.OngoingTaskError) string {
	task := e.Name() + " (taskId " + monoflake.ID(e.TaskID).String() + ", workspaceId " + monoflake.ID(e.WorkspaceID).String() + ")"
	if e.More > 0 {
		task += fmt.Sprintf(" and %d more", e.More)
	}
	return entity.ErrAnotherTaskOngoing.Error() + ": " + task
}
