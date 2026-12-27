// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "time"

// TerminalText is what a workspace's terminals showed, as plain text: a
// question waiting on one, and the newest last screen of one that stopped. It
// is terminal output, never to be stored or logged.
type TerminalText struct {
	QuestionSessionID int64
	Question          string
	ScreenSessionID   int64
	Screen            string
	ScreenAt          time.Time
}
