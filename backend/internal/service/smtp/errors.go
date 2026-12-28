// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"errors"
	"net/textproto"
)

type err string

func (e err) Error() string { return string(e) }

const errNoAuth err = "smtp: server doesn't support AUTH"

// Outcome is what a failed Send left behind.
type Outcome int

const (
	// Unclear is a failure after which the message may have gone out.
	Unclear Outcome = iota
	// NoServer is nothing sent, by a fault of the mail server, the way to it
	// or its settings: it says nothing of the recipient.
	NoServer
	// Later is this message refused for a while.
	Later
	// Refused is this message refused for good.
	Refused
)

// How far a send got: to the recipient, to the message, and to its end.
const (
	stageServer = iota
	stageMessage
	stageSent
)

// stageError is a send's failure and how far it got.
type stageError struct {
	stage int
	err   error
}

func (e *stageError) Error() string { return e.err.Error() }
func (e *stageError) Unwrap() error { return e.err }

// OutcomeOf is what err, a Send's failure, left behind. An err it does not
// know is Unclear.
func OutcomeOf(err error) Outcome {
	var at *stageError
	if !errors.As(err, &at) {
		return Unclear
	}
	if at.stage == stageServer {
		return NoServer
	}
	var reply *textproto.Error
	switch {
	case errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 500:
		return Later
	case errors.As(err, &reply):
		return Refused
	case at.stage == stageSent:
		return Unclear
	}
	return NoServer
}
