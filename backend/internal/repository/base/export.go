// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// The few helpers an edition's own repository shares with this one, so its
// transactions take the same locks and write the same history. Each is the
// unexported function of the same name.

// First reads the one row q finds into a T, or ErrNotFound.
func First[T any](q *gorm.DB) (T, error) { return first[T](q) }

// TeamMember is the user's membership of the team; ErrNotFound when they
// are not in it.
func TeamMember(tx *gorm.DB, teamID, userID int64) (model.TeamMember, error) {
	return member(tx, teamID, userID)
}

// LockTeam holds the team's row until the transaction ends, without moving
// its version; ErrNotFound when the team is gone.
func LockTeam(tx *gorm.DB, teamID int64) error { return lockTeam(tx, teamID) }

// ChangeTeam moves the team's version on from version, as callerID, and
// returns the new one; see changeTeam.
func ChangeTeam(tx *gorm.DB, teamID, callerID, version int64, at time.Time) (int64, error) {
	return changeTeam(tx, teamID, callerID, version, at)
}

// RecordTeamActivity writes the activity of a team's change, in its
// transaction.
func RecordTeamActivity(tx *gorm.DB, act model.TeamManagementActivity) error { return record(tx, act) }

// HasIssueKey and SetIssueKey are SetTeamIssueKey's two steps, for a change
// that sets the key in a transaction of its own.
func HasIssueKey(tx *gorm.DB, teamID, callerID int64, key string) (bool, error) {
	return hasIssueKey(tx, teamID, callerID, key)
}

func SetIssueKey(tx *gorm.DB, teamID int64, key string, act model.TeamManagementActivity) error {
	return setIssueKey(tx, teamID, key, act)
}

// RecordTaskStateTransition writes a task's move from one state to another
// to its history, as every core change does.
func RecordTaskStateTransition(tx *gorm.DB, t model.Task, from, to model.TaskState) error {
	return recordTaskStateTransition(tx, t, from, to)
}

// EscapeLike escapes s for a LIKE pattern with ESCAPE '\'.
func EscapeLike(s string) string { return likeEscaper.Replace(s) }

// WorkspaceIDTables are the tables whose workspace_id a workspace's reset
// moves, the edition's included.
func WorkspaceIDTables() []any { return slices.Concat(workspaceIDTables, hooks.WorkspaceIDTables) }
