// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teams

import (
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// Hooks are another add-on's part in Teams' own changes, as addon.Hooks are
// in the server's: each runs inside the transaction of the change it
// follows, on tx, so the add-on's rows move with Teams' or not at all; an
// error rolls the change back. A nil hook does nothing. They run only while
// Teams is on, since no team changes while it is off. The fields of
// addon.Hooks of the same names run after them, until they are removed.
//
// A hook writes only its add-on's own tables, and reads what it needs in tx:
// it must not start another transaction, nor publish anything itself, since
// the change may still roll back. It tells of its change with
// addon.AfterCommit.
type Hooks struct {
	// TeamDeleting runs before a team's rows go.
	TeamDeleting func(tx *gorm.DB, teamID int64) error
	// MemberLeaving runs once userID is out of the team, which they left or
	// callerID removed them from, before their shares go.
	MemberLeaving func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error
	// WorkspaceUnshared runs when a workspace stops being shared with a
	// team, or its tasks, shared until then, are held back from the team.
	WorkspaceUnshared func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error
	// PanoDocUnshared runs when a Pano doc leaves a team, its share gone. A
	// doc deleted is told by the server's addon.Hooks.PanoDocDeleted, which
	// runs whether Teams is on or not.
	PanoDocUnshared func(tx *gorm.DB, teamID, docID int64) error
}

// added are the hooks other add-ons added, in the order they added them.
var added struct {
	mu  sync.Mutex
	all []Hooks
}

// AddHooks adds an add-on's hooks to Teams' changes, after those added
// before. Call it from the add-on's init: an add-on that imports this
// package is registered after Teams, and its hooks are there before Teams
// is built.
func AddHooks(h Hooks) {
	added.mu.Lock()
	defer added.mu.Unlock()
	added.all = append(added.all, h)
}

// addedHooks are the hooks added so far.
func addedHooks() []Hooks {
	added.mu.Lock()
	defer added.mu.Unlock()
	return added.all
}

// runHooks calls each added hook pick gives, in turn, and last after them,
// until one fails. A nil one is skipped.
func runHooks[F any](pick func(Hooks) F, last F, call func(F) error) error {
	for _, h := range addedHooks() {
		if err := callHook(pick(h), call); err != nil {
			return err
		}
	}
	return callHook(last, call)
}

// callHook calls f, unless it is nil.
func callHook[F any](f F, call func(F) error) error {
	if reflect.ValueOf(f).IsNil() {
		return nil
	}
	return call(f)
}

// hookDeps are the team rows' changes' Deps: lockUser, and the hooks other
// add-ons added, run as each change happens, then the server's of the same
// name (Host.Hooks, which runs every registered add-on's addon.Hooks), in
// the same transaction: an add-on that still sets those four fields is
// heard until a later release removes them.
func hookDeps(lockUser func(tx *gorm.DB, userID int64) error, server addon.Hooks) teamrepo.Deps {
	return teamrepo.Deps{
		LockUser: lockUser,
		TeamDeleting: func(tx *gorm.DB, teamID int64) error {
			return runHooks(func(h Hooks) func(*gorm.DB, int64) error { return h.TeamDeleting }, server.TeamDeleting,
				func(f func(*gorm.DB, int64) error) error { return f(tx, teamID) })
		},
		MemberLeaving: func(tx *gorm.DB, teamID, callerID, userID int64, at time.Time) error {
			return runHooks(func(h Hooks) func(*gorm.DB, int64, int64, int64, time.Time) error { return h.MemberLeaving }, server.MemberLeaving,
				func(f func(*gorm.DB, int64, int64, int64, time.Time) error) error {
					return f(tx, teamID, callerID, userID, at)
				})
		},
		WorkspaceUnshared: func(tx *gorm.DB, teamID, workspaceID, userID int64, at time.Time) error {
			return runHooks(func(h Hooks) func(*gorm.DB, int64, int64, int64, time.Time) error { return h.WorkspaceUnshared }, server.WorkspaceUnshared,
				func(f func(*gorm.DB, int64, int64, int64, time.Time) error) error {
					return f(tx, teamID, workspaceID, userID, at)
				})
		},
		PanoDocUnshared: func(tx *gorm.DB, teamID, docID int64) error {
			return runHooks(func(h Hooks) func(*gorm.DB, int64, int64) error { return h.PanoDocUnshared }, server.PanoDocUnshared,
				func(f func(*gorm.DB, int64, int64) error) error { return f(tx, teamID, docID) })
		},
	}
}

// built is whether Teams was built in this start.
var built atomic.Bool

// Built is whether Teams was built in this start: on, with its routes and
// hooks running. An add-on that needs Teams checks it in its own Build,
// which runs after Teams': it registered after Teams, as it imports this
// package. Teams' setting alone does not say it: a start that never built
// it, or failed to, leaves this false.
func Built() bool { return built.Load() }
