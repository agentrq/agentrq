// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

// Draft is one frame of the answer a native agent is still writing, for the
// pages watching its task. Text is the answer from byte Offset on: the whole
// of it when Full, else what was added since the frame before. Thought is a
// line of its latest reasoning. A draft is never stored: the turn's reply is.
type Draft struct {
	Turn    int64
	Offset  int
	Text    string
	Full    bool
	Thought string
}

// DraftSnapshot is a task's draft as it stands: what a page opened mid-turn
// starts from.
type DraftSnapshot struct {
	Turn    int64
	Text    string
	Thought string
}
