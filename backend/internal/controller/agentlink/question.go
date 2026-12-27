// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"time"
)

// Question is something a native agent asks the human, exactly as the elicit
// tool would: a form to fill in, or a link to visit and confirm.
type Question struct {
	Mode            string         // "form" | "url"
	Message         string         // the question
	RequestedSchema map[string]any // form only
	URL             string         // url only
	Timeout         time.Duration  // <= 0 means an hour; capped at an hour
	Card            *TakenQuestion // the card already asking it, nil for none
	// Reaches says whether an answer still gets to the agent; nil for always. One
	// that does not is kept on the card for whoever takes the turn over.
	Reaches func() bool
	// LinkID is the link asking, which tells once its agent has the answer.
	LinkID string
}

// Answer is what came back.
type Answer struct {
	Action  string         // "accept" | "decline" | "cancel"
	Content map[string]any // form answers when accepted
	// ID is the question's, for an answer to be confirmed; "" for one that
	// stands whatever happens.
	ID string
}

// ErrQuestionCompleted is the cause a question's context is cancelled with
// when the agent finished what it asked by itself — a login it completed while
// the card was open. AskHuman then closes the card and answers "accept".
const ErrQuestionCompleted err = "the agent completed the question itself"

// ErrTurnMoves is the cause a waiting request or question is cancelled with
// when its turn goes on elsewhere: its card stays open for whoever takes the
// turn over.
const ErrTurnMoves err = "the turn goes on on another connection"
