// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"errors"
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
}

// Answer is what came back.
type Answer struct {
	Action  string         // "accept" | "decline" | "cancel"
	Content map[string]any // form answers when accepted
}

// SignInRequest is a link the agent asked the human to sign in at before
// there was a task to ask in, such as a device code at connect: it is shown on
// the workspace rather than in a task of its own.
type SignInRequest struct {
	RequestID string
	Message   string
	URL       string
	ExpiresAt time.Time
}

// ErrQuestionCompleted is the cause a question's context is cancelled with
// when the agent finished what it asked by itself — a login it completed while
// the card was open. AskHuman then closes the card and answers "accept".
var ErrQuestionCompleted = errors.New("the agent completed the question itself")
