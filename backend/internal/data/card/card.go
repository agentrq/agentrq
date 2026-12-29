// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package card is the one rule of when a task waits for a person on a card of
// its thread, an approval or a question of its agent: while the task is open
// and the card is pending, however many messages came after it. The repository
// asks it in SQL and everything above it in Go, and the two must agree; the
// web app's is frontend/src/composables/useWaiting.js. It imports nothing of
// ours.
package card

import (
	"strings"
	"time"
)

// The metadata types of the two cards.
const (
	Permission  = "permission_request"
	Elicitation = "elicitation_request"
)

// MaxWait is the longest the elicit tool waits (mcp's elicitMaxTimeout).
// Questions asked before they carried an expiresAt are past their deadline
// once this has passed.
const MaxWait = time.Hour

// DeadlineLayout is how the server writes a question's expiresAt, in UTC. A
// value of any other shape counts as none, here and in the repository's SQL,
// which compares it as text.
const DeadlineLayout = "2006-01-02T15:04:05Z"

// Open reports whether a task in status can still wait for anybody.
func Open(status string) bool { return status != "completed" && status != "rejected" }

// Deadline is when the question with metadata meta, asked at askedAt, stops
// taking an answer.
func Deadline(meta map[string]any, askedAt time.Time) time.Time {
	if s, ok := meta["expiresAt"].(string); ok && len(s) == len(DeadlineLayout) {
		if at, err := time.Parse(DeadlineLayout, s); err == nil {
			return at
		}
	}
	return askedAt.Add(MaxWait)
}

// Waits reports whether the message with metadata meta, written at askedAt, is
// a card still waiting at now: a pending approval, or a pending question whose
// deadline has not passed.
func Waits(meta map[string]any, askedAt, now time.Time) bool {
	if meta["status"] != "pending" {
		return false
	}
	switch meta["type"] {
	case Permission:
		return true
	case Elicitation:
		return now.Before(Deadline(meta, askedAt))
	}
	return false
}

// Asks reports whether an agent's plain message puts a question to the person:
// it ends in a question mark.
func Asks(text string) bool {
	return strings.HasSuffix(strings.TrimRight(text, " \t\n\r"), "?")
}
