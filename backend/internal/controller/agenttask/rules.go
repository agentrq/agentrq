// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"fmt"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The rules a task keeps, whoever changes it: the CRUD controller applies them
// too.

// Statuses is every status a task can hold.
var Statuses = []string{
	"notstarted",
	"ongoing",
	"blocked",
	"completed",
	"rejected",
	"cron",
}

// CheckStatusChange refuses a change of a task's status from one to another: a
// scheduled task stays one, and only a status a task can hold is taken, as it
// is written.
func CheckStatusChange(from, to string) error {
	if from == "cron" {
		return entity.ErrTaskScheduled
	}
	if !slices.Contains(Statuses, to) {
		return fmt.Errorf("%w: %s", entity.ErrInvalidTaskStatus, to)
	}
	return nil
}

// ValidAssignee reports whether a task can be given to a.
func ValidAssignee(a string) bool {
	return a == "human" || a == "agent"
}
