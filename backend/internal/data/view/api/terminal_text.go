// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import "time"

// TerminalText is what a workspace's terminals showed, as plain text.
type TerminalText struct {
	QuestionSessionID string     `json:"questionSessionId,omitempty"`
	Question          string     `json:"question,omitempty"`
	ScreenSessionID   string     `json:"screenSessionId,omitempty"`
	Screen            string     `json:"screen,omitempty"`
	ScreenAt          *time.Time `json:"screenAt,omitempty"`
}
