// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

type err string

func (e err) Error() string { return string(e) }

// TaskClosedError refuses to approve or reject a task that is completed or
// rejected already. It is shown to the person as it is.
type TaskClosedError struct{ Status string }

func (e *TaskClosedError) Error() string {
	return "This task is already " + e.Status + ", so nothing was changed. Reopen it first."
}

// AnswerRefusal is why an answer to an agent's request was not used, written
// for whoever gave it: it is shown to them as it is.
type AnswerRefusal string

func (e AnswerRefusal) Error() string { return string(e) }

// MayBeStoredError is the failure of a write that may have been stored all
// the same: it came as the database committed.
type MayBeStoredError struct{ Err error }

func (e MayBeStoredError) Error() string { return e.Err.Error() }

func (e MayBeStoredError) Unwrap() error { return e.Err }
