// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Hooks are what an edition adds to the repository's own changes: each runs
// inside the transaction of the change it follows, so the edition's rows move
// with core's or not at all. A nil hook does nothing and costs nothing; the
// open-source edition sets none.
type Hooks struct {
	// TaskChanged follows a task whose status changed, its row held.
	TaskChanged func(tx *gorm.DB, t model.Task) error
	// TaskMoved follows a task moved to another workspace, its row held;
	// it may change the task.
	TaskMoved func(tx *gorm.DB, t *model.Task) error
	// TaskDeleting runs first when a task is deleted; tasks selects its row.
	TaskDeleting func(tx *gorm.DB, tasks *gorm.DB, userID int64, at time.Time) error
	// TasksDeleted runs with the rows naming deleted tasks; taskIDs is a
	// subquery or a slice of their ids.
	TasksDeleted func(tx *gorm.DB, taskIDs any) error
	// WorkspaceArchived follows a workspace archived by userID at at.
	WorkspaceArchived func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error
	// WorkspaceDeleting runs first when a workspace is deleted, and
	// WorkspaceDeleted after its row is gone.
	WorkspaceDeleting func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error
	WorkspaceDeleted  func(tx *gorm.DB, workspaceID int64) error
	// WorkspaceIDReset moves what userID's workspace oldID created to newID,
	// and WorkspaceIDTables are more tables whose workspace_id a reset moves.
	WorkspaceIDReset  func(tx *gorm.DB, userID, oldID, newID int64) error
	WorkspaceIDTables []any
	// TeamDeleting runs before a team's rows go.
	TeamDeleting func(tx *gorm.DB, teamID int64) error
	// MemberLeaving runs when userID leaves the team or callerID removes them.
	MemberLeaving func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error
	// WorkspaceUnshared runs when a workspace stops being shared with a
	// team, or its tasks are held back from it.
	WorkspaceUnshared func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error
	// PanoDocUnshared runs when a doc leaves a team, or every team when teamID is 0.
	PanoDocUnshared func(tx *gorm.DB, teamID, docID int64) error
	// SaveTrigger saves an event trigger with a target other than a
	// workspace, calling write; OrphanedTriggers deletes such triggers left
	// with no target.
	SaveTrigger      func(db *gorm.DB, t model.EventTrigger, write func(*gorm.DB, any) *gorm.DB) error
	OrphanedTriggers func(tx *gorm.DB) *gorm.DB
}

// ErrNoTriggerTarget is a trigger naming a target this edition does not have.
var ErrNoTriggerTarget = errors.New("the trigger's target is not available")

var hooks Hooks

// SetHooks sets the edition's hooks, once, before the repository is used.
func SetHooks(h Hooks) { hooks = h }

// run calls a hook that returns only an error, when it is set.
func run(set bool, call func() error) error {
	if !set {
		return nil
	}
	return call()
}

// saveEventTrigger writes a trigger with write. One with a target other
// than a workspace is the edition's to check and save: without one,
// ErrNoTriggerTarget.
func saveEventTrigger(db *gorm.DB, t model.EventTrigger, write func(*gorm.DB, any) *gorm.DB) error {
	if t.ProjectID == 0 {
		return write(db, &t).Error
	}
	if hooks.SaveTrigger == nil {
		return ErrNoTriggerTarget
	}
	return hooks.SaveTrigger(db, t, write)
}

// Follower is an edition hearing what repository calls changed in its own
// rows on the way, as its hooks ran in their transactions, to tell whoever
// follows those rows once the calls have succeeded: a transaction publishes
// nothing itself.
type Follower interface {
	// Follow is ctx collecting the changes, and tell, which tells of them,
	// put down to userID and, when not 0, teamID.
	Follow(ctx context.Context) (collecting context.Context, tell func(ctx context.Context, userID, teamID int64))
	// TeamPartsDropped tells a team's open pages that a change may have
	// taken parts off what the edition keeps for the team.
	TeamPartsDropped(ctx context.Context, userID, teamID int64)
}

// Follow is f's Follow, or ctx and a tell that does nothing when f is nil.
func Follow(f Follower, ctx context.Context) (context.Context, func(ctx context.Context, userID, teamID int64)) {
	if f == nil {
		return ctx, tellNothing
	}
	return f.Follow(ctx)
}

func tellNothing(context.Context, int64, int64) {}
