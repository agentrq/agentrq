// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"database/sql"
	"reflect"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// hookSet are the hooks of every add-on registered, on or off, each in the
// order the add-ons registered, a nil one left out: with no add-on, a change runs none
// and costs nothing more.
type hookSet struct {
	taskChanged       []func(*gorm.DB, addon.Task) error
	taskMoved         []func(*gorm.DB, addon.Task, int64) error
	taskDeleting      []func(*gorm.DB, *gorm.DB, int64, time.Time) error
	tasksDeleted      []func(*gorm.DB, any) error
	workspaceArchived []func(*gorm.DB, int64, int64, time.Time) error
	workspaceDeleting []func(*gorm.DB, int64, int64, time.Time) error
	workspaceDeleted  []func(*gorm.DB, int64) error
	workspaceIDReset  []func(*gorm.DB, int64, int64, int64) error
	workspaceMoved    []func(*gorm.DB, int64, int64, int64) error
	accountMoved      []func(*gorm.DB, int64, int64) error
	workspaceMerged   []func(*gorm.DB, int64, int64, int64) error
	accountIDReset    []func(*gorm.DB, int64, int64) error
	panoDocDeleted    []func(*gorm.DB, int64) error
	accountDeleting   []func(*gorm.DB, int64, string, time.Time) error
	accountDeleted    []func(*gorm.DB, int64, time.Time) error
	accountEmptied    []func(*gorm.DB, int64, time.Time) error
	accountCreated    []func(*gorm.DB, addon.Account) error
	objectCreated     []func(*gorm.DB, addon.Object) error
	agentStarting     []func(*gorm.DB, addon.AgentSession) error
	// keepsApart is whether an add-on with rows on workspaces has no
	// WorkspaceMerged, so that no two can be merged.
	keepsApart bool
}

var hooks hookSet

// SetHooks sets the hooks of every add-on registered, in the order they
// registered, once at start, before the repository changes anything. Until
// then there are none, as with no add-on registered.
func SetHooks(all []addon.Hooks) {
	hooks = hookSetOf(all)
}

func hookSetOf(all []addon.Hooks) hookSet {
	var s hookSet
	for _, h := range all {
		s.taskChanged = withHook(s.taskChanged, h.TaskChanged)
		s.taskMoved = withHook(s.taskMoved, h.TaskMoved)
		s.taskDeleting = withHook(s.taskDeleting, h.TaskDeleting)
		s.tasksDeleted = withHook(s.tasksDeleted, h.TasksDeleted)
		s.workspaceArchived = withHook(s.workspaceArchived, h.WorkspaceArchived)
		s.workspaceDeleting = withHook(s.workspaceDeleting, h.WorkspaceDeleting)
		s.workspaceDeleted = withHook(s.workspaceDeleted, h.WorkspaceDeleted)
		s.workspaceIDReset = withHook(s.workspaceIDReset, h.WorkspaceIDReset)
		s.workspaceMoved = withHook(s.workspaceMoved, h.WorkspaceMoved)
		s.accountMoved = withHook(s.accountMoved, h.AccountMoved)
		s.workspaceMerged = withHook(s.workspaceMerged, h.WorkspaceMerged)
		s.keepsApart = s.keepsApart || h.WorkspaceMerged == nil && (h.WorkspaceIDReset != nil || h.WorkspaceMoved != nil ||
			h.WorkspaceArchived != nil || h.WorkspaceDeleting != nil || h.WorkspaceDeleted != nil)
		s.accountIDReset = withHook(s.accountIDReset, h.AccountIDReset)
		s.panoDocDeleted = withHook(s.panoDocDeleted, h.PanoDocDeleted)
		s.accountDeleting = withHook(s.accountDeleting, h.AccountDeleting)
		s.accountDeleted = withHook(s.accountDeleted, h.AccountDeleted)
		s.accountEmptied = withHook(s.accountEmptied, h.AccountEmptied)
		s.accountCreated = withHook(s.accountCreated, h.AccountCreated)
		s.objectCreated = withHook(s.objectCreated, h.ObjectCreated)
		s.agentStarting = withHook(s.agentStarting, h.AgentStarting)
	}
	return s
}

// Hooks are the hooks of every add-on registered, as Host.Hooks gives
// them: each runs theirs in turn, as the hooks are when it runs, until one
// fails.
func Hooks() addon.Hooks {
	return addon.Hooks{
		TaskChanged: func(tx *gorm.DB, t addon.Task) error {
			return runHooks(hooks.taskChanged, func(f func(*gorm.DB, addon.Task) error) error { return f(tx, t) })
		},
		TaskMoved: func(tx *gorm.DB, t addon.Task, from int64) error {
			return runHooks(hooks.taskMoved, func(f func(*gorm.DB, addon.Task, int64) error) error { return f(tx, t, from) })
		},
		TaskDeleting: func(tx *gorm.DB, tasks *gorm.DB, userID int64, at time.Time) error {
			return runHooks(hooks.taskDeleting, func(f func(*gorm.DB, *gorm.DB, int64, time.Time) error) error { return f(tx, tasks, userID, at) })
		},
		TasksDeleted: func(tx *gorm.DB, taskIDs any) error {
			return runHooks(hooks.tasksDeleted, func(f func(*gorm.DB, any) error) error { return f(tx, taskIDs) })
		},
		WorkspaceArchived: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			return runHooks(hooks.workspaceArchived, func(f func(*gorm.DB, int64, int64, time.Time) error) error { return f(tx, workspaceID, userID, at) })
		},
		WorkspaceDeleting: func(tx *gorm.DB, workspaceID, userID int64, at time.Time) error {
			return runHooks(hooks.workspaceDeleting, func(f func(*gorm.DB, int64, int64, time.Time) error) error { return f(tx, workspaceID, userID, at) })
		},
		WorkspaceDeleted: func(tx *gorm.DB, workspaceID int64) error {
			return runHooks(hooks.workspaceDeleted, func(f func(*gorm.DB, int64) error) error { return f(tx, workspaceID) })
		},
		WorkspaceIDReset: func(tx *gorm.DB, userID, oldID, newID int64) error {
			return runHooks(hooks.workspaceIDReset, func(f func(*gorm.DB, int64, int64, int64) error) error { return f(tx, userID, oldID, newID) })
		},
		WorkspaceMoved: func(tx *gorm.DB, workspaceID, fromUserID, toUserID int64) error {
			return runHooks(hooks.workspaceMoved, func(f func(*gorm.DB, int64, int64, int64) error) error {
				return f(tx, workspaceID, fromUserID, toUserID)
			})
		},
		AccountMoved: func(tx *gorm.DB, fromUserID, toUserID int64) error {
			return runHooks(hooks.accountMoved, func(f func(*gorm.DB, int64, int64) error) error { return f(tx, fromUserID, toUserID) })
		},
		WorkspaceMerged: func(tx *gorm.DB, userID, workspaceID, otherID int64) error {
			return runHooks(hooks.workspaceMerged, func(f func(*gorm.DB, int64, int64, int64) error) error {
				return f(tx, userID, workspaceID, otherID)
			})
		},
		AccountIDReset: func(tx *gorm.DB, oldID, newID int64) error {
			return runHooks(hooks.accountIDReset, func(f func(*gorm.DB, int64, int64) error) error { return f(tx, oldID, newID) })
		},
		PanoDocDeleted: func(tx *gorm.DB, docID int64) error {
			return runHooks(hooks.panoDocDeleted, func(f func(*gorm.DB, int64) error) error { return f(tx, docID) })
		},
		AccountDeleting: func(tx *gorm.DB, userID int64, email string, at time.Time) error {
			return runHooks(hooks.accountDeleting, func(f func(*gorm.DB, int64, string, time.Time) error) error { return f(tx, userID, email, at) })
		},
		AccountDeleted: func(tx *gorm.DB, userID int64, at time.Time) error {
			return runHooks(hooks.accountDeleted, func(f func(*gorm.DB, int64, time.Time) error) error { return f(tx, userID, at) })
		},
		AccountEmptied: func(tx *gorm.DB, userID int64, at time.Time) error {
			return runHooks(hooks.accountEmptied, func(f func(*gorm.DB, int64, time.Time) error) error { return f(tx, userID, at) })
		},
		AccountCreated: func(tx *gorm.DB, a addon.Account) error {
			return runHooks(hooks.accountCreated, func(f func(*gorm.DB, addon.Account) error) error { return f(tx, a) })
		},
		ObjectCreated: func(tx *gorm.DB, o addon.Object) error {
			return runHooks(hooks.objectCreated, func(f func(*gorm.DB, addon.Object) error) error { return f(tx, o) })
		},
		AgentStarting: func(tx *gorm.DB, s addon.AgentSession) error {
			return runHooks(hooks.agentStarting, func(f func(*gorm.DB, addon.AgentSession) error) error { return f(tx, s) })
		},
	}
}

// withHook is fs with f, unless f is nil.
func withHook[F any](fs []F, f F) []F {
	if reflect.ValueOf(f).IsNil() {
		return fs
	}
	return append(fs, f)
}

// runHooks calls each of fs in turn, until one fails.
func runHooks[F any](fs []F, call func(F) error) error {
	for _, f := range fs {
		if err := call(f); err != nil {
			return err
		}
	}
	return nil
}

// change runs fn in a transaction whose hooks may queue work with
// addon.AfterCommit: it runs once the transaction commits, never if it rolls
// back. Inside another change, it waits for that one to commit too.
func (r *repository) change(ctx context.Context, fn func(tx *gorm.DB) error, opts ...*sql.TxOptions) error {
	ctx, done := addon.WithAfterCommit(ctx)
	err := r.conn(ctx).Transaction(fn, opts...)
	done(err)
	return err
}

// create inserts row, a top-level object of an account's, and runs the
// ObjectCreated hooks for what object answers once it is in.
func (r *repository) create(ctx context.Context, row any, object func() addon.Object) error {
	return r.change(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		o := object()
		return objectCreated(tx, o.Type, o.ID, o.UserID)
	})
}

// objectCreated runs the ObjectCreated hooks for a top-level object made in tx.
func objectCreated(tx *gorm.DB, t addon.ObjectType, id, userID int64) error {
	o := addon.Object{Type: t, ID: id, UserID: userID}
	return runHooks(hooks.objectCreated, func(f func(*gorm.DB, addon.Object) error) error { return f(tx, o) })
}

// taskMoved runs the TaskMoved hooks for t, moved from workspace fromID.
func taskMoved(tx *gorm.DB, t model.Task, fromID int64) error {
	return runHooks(hooks.taskMoved, func(f func(*gorm.DB, addon.Task, int64) error) error { return f(tx, addOnTask(t), fromID) })
}

// addOnTask is a task as a hook reads it.
func addOnTask(t model.Task) addon.Task {
	return addon.Task{ID: t.ID, UserID: t.UserID, WorkspaceID: t.WorkspaceID, Title: t.Title, Status: t.Status, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}
