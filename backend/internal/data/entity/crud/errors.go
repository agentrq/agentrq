// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

type err string

func (e err) Error() string { return string(e) }

// ErrOtherMachine refuses what a machine said of a session another runs.
const ErrOtherMachine err = "the session is another machine's"

// TaskClosedError refuses to approve or reject a task that is completed or
// rejected already. It is shown to the person as it is.
type TaskClosedError struct{ Status string }

// TakenMoved says, in the place of a status, that a task was taken from a
// workspace's agent by moving it away.
const TakenMoved = "moved"

func (e *TaskClosedError) Error() string {
	return "This task is already " + e.Status + ", so nothing was changed. Reopen it first."
}

// CheckClosedCard refuses, with a TaskClosedError, an update that would answer
// a card that its task closed: any other answer to a question, an allow to a
// permission request, or either waiting again. Called under the card's lock: an
// answer and a close at the same moment leave one of the two. An update that
// takes the close off the card is of an answer the agent had before it.
func CheckClosedCard(card, update map[string]any) error {
	closed, _ := card["taskClosed"].(string)
	status, answers := update["status"]
	if had, taken := update["taskClosed"]; taken && had == nil {
		return nil
	}
	if closed == "" || !answers || status == card["status"] {
		return nil
	}
	if card["type"] == "elicitation_request" {
		if status == "cancel" {
			return nil
		}
	} else if status != "allow" && status != "allow_always" && status != "pending" {
		return nil
	}
	return &TaskClosedError{Status: closed}
}

// AnswerRefusal is why an answer to an agent's request was not used, written
// for whoever gave it: it is shown to them as it is.
type AnswerRefusal string

func (e AnswerRefusal) Error() string { return string(e) }

// ErrAnswerNotSaved refuses an answer that could not be stored: the request
// waits on, for the person to answer again.
const ErrAnswerNotSaved AnswerRefusal = "Your answer could not be saved, so it was not used. Please try again."

// MayBeStoredError is the failure of a write that may have been stored all
// the same: it came as the database committed.
type MayBeStoredError struct{ Err error }

func (e MayBeStoredError) Error() string { return e.Err.Error() }

func (e MayBeStoredError) Unwrap() error { return e.Err }
