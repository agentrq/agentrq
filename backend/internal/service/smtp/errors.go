// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"errors"
	"net/textproto"
	"regexp"
	"strings"
)

type err string

func (e err) Error() string { return string(e) }

const errNoAuth err = "smtp: server doesn't support AUTH"

// Outcome is what a failed Send left behind.
type Outcome int

const (
	// Unclear is a failure after which the message may have gone out.
	Unclear Outcome = iota
	// NoServer is nothing sent, by a fault of the mail server, the way to it,
	// its settings, or what it allows the sender: it says nothing of the
	// recipient.
	NoServer
	// Dropped is nothing sent: the connection was lost, or nothing answered,
	// once the recipient was named. Either may be why.
	Dropped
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
	case errors.As(err, &reply) && ofTheSender(reply):
		return NoServer
	case errors.As(err, &reply) && reply.Code >= 400 && reply.Code < 500:
		return Later
	case errors.As(err, &reply):
		return Refused
	case at.stage == stageSent:
		return Unclear
	}
	return Dropped
}

// status is the enhanced status code a reply may begin with (RFC 3463), its
// middle number the subject.
var status = regexp.MustCompile(`^[45]\.(\d{1,3})\.(\d{1,3})`)

// ofTheSender is whether a reply about one message speaks of the server or of
// what it allows the sender, a quota or relaying, and so of every message.
func ofTheSender(reply *textproto.Error) bool {
	if reply.Code == 421 || reply.Code == 454 {
		return true
	}
	// Words first: some servers give a sender's quota a mailbox's status.
	said := strings.ToLower(reply.Msg)
	for _, words := range []string{"sending limit", "sending rate", "sending quota", "rate limit", "throttl", "message quota", "submissionquota", "relay"} {
		if strings.Contains(said, words) {
			return true
		}
	}
	m := status.FindStringSubmatch(reply.Msg)
	if m == nil {
		return false
	}
	switch m[1] {
	case "3", "4", "7": // the mail system, the network, policy
		return true
	}
	return false
}
