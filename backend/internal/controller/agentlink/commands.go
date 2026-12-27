// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"slices"
	"strings"
)

// Command is one slash command the connected agent offers.
type Command struct {
	// Name is typed as /<name> at the start of a message.
	Name string `json:"name"`
	// Description says what the command does, and may be empty: the name is
	// what gets invoked, and an agent is not obliged to explain itself.
	Description string `json:"description,omitempty"`
	// Hint describes the argument, for the commands that take one.
	Hint string `json:"hint,omitempty"`
}

// CommandsReport is the slash commands a session reports it offers.
type CommandsReport struct {
	TaskID    string
	SessionID string
	Commands  []Command
}

// CommandsSnapshot is what one connected session last reported.
//
// SessionID is the *agent's* session — see the note on keying in
// HandleAgentCommands — and is kept because it is the only thing tying a
// snapshot back to the conversation it came from when more than one session is
// connected.
type CommandsSnapshot struct {
	SessionID string
	Commands  []Command
}

// Opens reports whether text opens with one of the commands, up to its first
// space: "/web agent protocol" is "web" with an argument.
func (s *CommandsSnapshot) Opens(text string) bool {
	name, ok := strings.CutPrefix(text, "/")
	if s == nil || !ok {
		return false
	}
	if i := strings.IndexAny(name, " \t\r\n"); i >= 0 {
		name = name[:i]
	}
	return name != "" && slices.ContainsFunc(s.Commands, func(c Command) bool { return c.Name == name })
}
