// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"fmt"
	"slices"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// The rules a task keeps, whoever changes it: the CRUD controller applies them
// too.

// Statuses is every status a task can be given. Beside them a task may be
// "paused", which the server alone sets and ends.
var Statuses = []string{
	"notstarted",
	"ongoing",
	"blocked",
	"completed",
	"rejected",
	"cron",
}

// useStatuses is what a refused status is told to send: the statuses a task is
// moved to by hand. "cron" is the server's, set on a scheduled task.
const useStatuses = "Use ongoing, blocked, completed, rejected or notstarted"

// CheckStatusChange is the status a task moved from from takes when sent to,
// or why it cannot: a scheduled task stays one, only a status a task can hold
// is taken, written in any case, and a task is scheduled when it is made,
// never by its status.
func CheckStatusChange(from, to string) (string, error) {
	if from == "cron" {
		return "", entity.ErrTaskScheduled
	}
	if from == "paused" {
		return "", entity.ErrTaskPaused
	}
	// "cron" set by hand would have no schedule to run by, and could not be
	// changed back.
	if status := strings.ToLower(to); status != "cron" && slices.Contains(Statuses, status) {
		return status, nil
	}
	return "", fmt.Errorf("%w: %s. %s", entity.ErrInvalidTaskStatus, to, useStatuses)
}

// ValidAssignee reports whether a task can be given to a.
func ValidAssignee(a string) bool {
	return a == "human" || a == "agent"
}
