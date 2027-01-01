// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package smtp

import (
	"errors"
	"net/textproto"
	"regexp"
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
	// or its settings, before any recipient was named.
	NoServer
	// Dropped is nothing sent: the connection was lost, or nothing answered,
	// once the recipient was named. Either may be why.
	Dropped
	// Later is this message refused for a while.
	Later
	// Refused is this message refused for good.
	Refused
	// Held is nothing sent, the reply speaking of the server or of what it
	// allows the sender and not of the recipient. It is read from words, so a
	// caller waiting it out puts an end to that.
	Held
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
	case !errors.As(err, &reply) && at.stage == stageSent:
		return Unclear
	case reply == nil:
		return Dropped
	case ofTheSender(reply):
		return Held
	case reply.Code >= 400 && reply.Code < 500:
		return Later
	}
	return Refused
}

// addresses are what a reply repeats of who it is about, whose words say
// nothing of the server.
var addresses = regexp.MustCompile(`<[^<>]*>|\S+@\S+`)

// ofSender are what a server says about whoever is sending: that it may not
// relay, or has sent too much.
var ofSender = regexp.MustCompile(`(?i)relay(ing)?( access)?( is)? (denied|not permitted|not allowed)|unable to relay|` +
	`(sending|message) (limit|quota|rate)( limit)? (reached|exceeded)|rate limit(ed| reached| exceeded)|` +
	`throttling failure|submissionquotaexceeded`)

// passing is a status (RFC 3463) of the mail system, the network or a policy,
// for now.
var passing = regexp.MustCompile(`^4\.[347]\.\d`)

// ofTheSender is whether a reply about one message speaks of the server or of
// what it allows the sender. A refusal for good says so only in so many words:
// by its status alone it is the recipient's.
func ofTheSender(reply *textproto.Error) bool {
	if reply.Code == 421 || reply.Code == 454 || ofSender.MatchString(addresses.ReplaceAllString(reply.Msg, "")) {
		return true
	}
	return reply.Code < 500 && passing.MatchString(reply.Msg)
}
