// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package dataerr holds the errors a read or a write ends in that a handler
// must tell apart. The repository returns each under its own name, and
// controllers often pass it on as it came, so entity names the same value:
// a handler tests for it there, without importing the repository. It imports
// nothing of ours but the add-on API, whose errors these are.
package dataerr

import "github.com/agentrq/agentrq/backend/addon"

type err string

func (e err) Error() string { return string(e) }

// ErrNotFound is a row that is not there, or not the caller's:
// base.ErrNotFound and entity.ErrNotFound. It is the add-on API's own, so an
// add-on's code, which returns addon.ErrNotFound, and core's code tell a
// missing row the same way.
const ErrNotFound = addon.ErrNotFound

// ErrVersionConflict is a write made on a version of a doc or memory that
// has since changed: base.ErrVersionConflict and entity.ErrVersionConflict.
// It is the add-on API's own, as ErrNotFound is.
const ErrVersionConflict = addon.ErrVersionConflict

// ErrNoSignUp is a sign-up on a server whose accounts are kept by an add-on
// that does not run.
const ErrNoSignUp err = "only the root account can sign in to this server"

// ErrTaskPaused is a change of the status of a paused task, which only
// starting it again makes: base.ErrTaskPaused and entity.ErrTaskPaused.
const ErrTaskPaused err = "the task is paused, since the person it was from left: an admin of the account starts it again"

// ErrAccountMoving is a change of an account that is on its way to another one:
// base.ErrAccountMoving and entity.ErrAccountMoving.
const ErrAccountMoving err = "everything in this account is being moved to another organization: try again when that is done"

// ErrMaintenance is a write refused as the server is in maintenance mode:
// entity.ErrMaintenance and dbconn's refusal.
const ErrMaintenance err = "AgentRQ is in maintenance mode: nothing was saved, try again when it is over"

// ErrTooManyBlockers is a task given more blockers than it may have.
const ErrTooManyBlockers err = "a task has too many blockers"

// BlockerLoop is a link that would have tasks wait on each other: Path goes
// from the task back to itself, each waiting on the next.
type BlockerLoop struct{ Path []int64 }

func (*BlockerLoop) Error() string { return "the tasks would wait on each other" }
