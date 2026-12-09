// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

// Mode is one session mode the connected agent offers: Cursor's Agent, Plan
// and Ask, Claude's Manual and Plan.
type Mode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ModeReport is what a session reports about its mode. Modes lists only the
// ones that still ask the human before a tool runs, the only ones a person
// may pick; an empty Modes withdraws the offer.
type ModeReport struct {
	TaskID      string
	SessionID   string
	CurrentMode string
	Modes       []Mode
}

// ModeSnapshot is what one connected session last reported.
type ModeSnapshot struct {
	SessionID   string
	CurrentMode string
	Modes       []Mode
}
