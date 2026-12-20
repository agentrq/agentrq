// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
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
	teamDeleting      []func(*gorm.DB, int64) error
	memberLeaving     []func(*gorm.DB, int64, int64, int64, time.Time) error
	workspaceUnshared []func(*gorm.DB, int64, int64, int64, time.Time) error
	panoDocUnshared   []func(*gorm.DB, int64, int64) error
	panoDocDeleted    []func(*gorm.DB, int64) error
}

var hooks hookSet

// hooks start with core's team code's alone, as with no add-on registered.
func init() { hooks = hookSetOf(nil) }

// SetHooks sets the hooks of every add-on registered, in the order they
// registered, once at start, before the repository changes anything. Core's
// team code's run last, as an add-on registered after every other would.
func SetHooks(all []addon.Hooks) {
	hooks = hookSetOf(all)
}

func hookSetOf(all []addon.Hooks) hookSet {
	var s hookSet
	for _, h := range append(append([]addon.Hooks{}, all...), teamHooks()) {
		s.taskChanged = withHook(s.taskChanged, h.TaskChanged)
		s.taskMoved = withHook(s.taskMoved, h.TaskMoved)
		s.taskDeleting = withHook(s.taskDeleting, h.TaskDeleting)
		s.tasksDeleted = withHook(s.tasksDeleted, h.TasksDeleted)
		s.workspaceArchived = withHook(s.workspaceArchived, h.WorkspaceArchived)
		s.workspaceDeleting = withHook(s.workspaceDeleting, h.WorkspaceDeleting)
		s.workspaceDeleted = withHook(s.workspaceDeleted, h.WorkspaceDeleted)
		s.workspaceIDReset = withHook(s.workspaceIDReset, h.WorkspaceIDReset)
		s.teamDeleting = withHook(s.teamDeleting, h.TeamDeleting)
		s.memberLeaving = withHook(s.memberLeaving, h.MemberLeaving)
		s.workspaceUnshared = withHook(s.workspaceUnshared, h.WorkspaceUnshared)
		s.panoDocUnshared = withHook(s.panoDocUnshared, h.PanoDocUnshared)
		s.panoDocDeleted = withHook(s.panoDocDeleted, h.PanoDocDeleted)
	}
	return s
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
func (r *repository) change(ctx context.Context, fn func(tx *gorm.DB) error) error {
	ctx, done := addon.WithAfterCommit(ctx)
	err := r.conn(ctx).Transaction(fn)
	done(err)
	return err
}

// taskMoved runs the TaskMoved hooks for t, moved from workspace fromID.
func taskMoved(tx *gorm.DB, t model.Task, fromID int64) error {
	return runHooks(hooks.taskMoved, func(f func(*gorm.DB, addon.Task, int64) error) error { return f(tx, addOnTask(t), fromID) })
}

// addOnTask is a task as a hook reads it.
func addOnTask(t model.Task) addon.Task {
	return addon.Task{ID: t.ID, UserID: t.UserID, WorkspaceID: t.WorkspaceID, Title: t.Title, Status: t.Status, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}
