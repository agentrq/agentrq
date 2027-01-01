// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The notes a turn can end with, for the human: why the agent stopped before
// it was done. They do not end the turn; the usage footer does (markTurnEnd),
// so the wording is free to change. A Stop the human pressed gets no note.
const (
	noteRefusal         = "⚠️ The agent declined to continue."
	noteMaxTokens       = "⚠️ The agent stopped: its answer reached the model's output limit."
	noteMaxTurnRequests = "⚠️ The agent stopped: it reached its limit of model requests for one turn."
	noteUnknownPrefix   = "⚠️ The agent stopped early: "
	noteProcessExited   = "⚠️ The agent stopped: its process exited."
	noteConnectionLost  = "⚠️ The agent stopped: the connection to its machine was lost."
	noteGatewayShutDown = "⚠️ The agent stopped: its gateway was shut down."
	noteRestarted       = "⚠️ The agent stopped: AgentRQ restarted."
	noteErrorPrefix     = "⚠️ The agent hit an error: "
	noteReplyToRestart  = "\n\nReply to start the agent again." // follows an error
	noteLoggedOut       = "⚠️ The agent logged out: its next session asks for a login again."
	noteSessionEnded    = "⚠️ The agent stopped: its session ended before the task was closed, so it is marked blocked. Reply to start it again."
	noteMoved           = "⚠️ The agent stopped: AgentRQ moved to another server."
	noteTurnUnread      = "⚠️ The agent stopped: AgentRQ moved to another server, which could not read this task's running work for ten minutes. The agent is asked to carry on."
	noteDenied          = "⚠️ The agent stopped because %s denied a command. It waits for you: write what it should do instead."
	noteDeniedQueued    = "⚠️ The agent stopped because %s denied a command. It goes on with what you wrote since."
)

// deniedPrompt goes before the next prompt of an agent that ended its turn
// over a no: one whose only no is to end the turn takes the command for
// interrupted otherwise, and asks for it again.
const deniedPrompt = "%s denied this command:\n%s\nDo not run it again unless %s for it."

// deniedBy is who said no, as a note and a prompt name them: by is the desktop
// extension, "" for the person.
func deniedBy(by string) (noted, told, unless string) {
	if by == "" {
		return "you", "The person", "they ask"
	}
	return "the extension \"" + by + "\"", "The extension \"" + by + "\"", "the person asks"
}

// carriesOnIn follows a note on a turn that is not carried on at once: the
// agent keeps being cut off, so it is left a while.
func carriesOnIn(wait time.Duration) string {
	minutes := int(math.Ceil(wait.Minutes()))
	if minutes == 1 {
		return " It carries on by itself in about a minute."
	}
	return fmt.Sprintf(" It carries on by itself in about %d minutes.", minutes)
}

// noticeContextLost titles the notice a task gets when the agent could not
// take its session up again, and the task goes on in a new one.
const noticeContextLost = "The agent's earlier context could not be restored"

// carryOnPrompt is what the agent is sent, with the task's id, to carry on
// with a task whose turn was cut off; taskBelow or readTaskFirst goes in it. It
// is the agent's alone: the person already has the note saying the agent
// stopped.
const carryOnPrompt = "[Reply to task %[1]s] The connection to AgentRQ was lost while you were working on this task. %[2]sCheck what is already done, then carry on from where you stopped."

// carryOnAfreshPrompt is carryOnPrompt for a new session, which remembers
// nothing of the task.
const carryOnAfreshPrompt = "[Reply to task %[1]s] You were working on this task when the connection to AgentRQ was lost, and your earlier session could not be restored. %[2]sCheck what is already done, in the files too, then finish the rest."

// taskBelow is for a prompt the task and its newest messages follow: a message
// sent while the agent was away reached nobody.
const taskBelow = "The task and its newest messages are below, so there is no need to get those. Some may not have reached you, and one may still be sent to you again: act on it once. " +
	"What is left out is marked: read it with task {\"action\": \"get\", \"payload\": {\"taskId\": \"%[1]s\", \"includeConversation\": true, \"limit\": 20}}, going on from its cursor. "

// readTaskFirst is for when they could not be read. It spells out both calls:
// get answers the oldest messages first, and what the agent missed is the
// newest.
const readTaskFirst = "First read the task and its newest messages, as some may not have reached you: " +
	"task {\"action\": \"get\", \"payload\": {\"taskId\": \"%[1]s\", \"includeConversation\": true}} answers the oldest 5 messages and the total; " +
	"call it again with \"cursor\": <total minus 10> and \"limit\": 10 for the newest. "

// maxNoteErrorRunes is how much of an agent's error message a note quotes.
const maxNoteErrorRunes = 200

// stopNote is the note a turn's stop reason ends it with, "" for none.
func stopNote(reason string) string {
	switch reason {
	case "end_turn":
		return ""
	case "refusal":
		return noteRefusal
	case "max_tokens":
		return noteMaxTokens
	case "max_turn_requests":
		return noteMaxTurnRequests
	case "cancelled":
		return "" // the human's own Stop: the toast already said so
	}
	return noteUnknownPrefix + reason + "."
}

func noteAnsweredWithError(message string) string {
	if utf8.RuneCountInString(message) > maxNoteErrorRunes {
		message = string([]rune(message)[:maxNoteErrorRunes])
	}
	return noteErrorPrefix + message
}

// groupThousands writes n the way the gateway's toLocaleString("en-US") does.
func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	var b strings.Builder
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return sign + b.String()
}

func contextPercent(u usageUpdate) (int64, bool) {
	if u.Size <= 0 {
		return 0, false
	}
	return int64(math.Round(float64(u.Used) / float64(u.Size) * 100)), true
}

// formatCost shows a fraction of a cent to four places, since "0.00 USD" says
// nothing, and anything else to two.
func formatCost(c cost) string {
	if c.Amount != 0 && math.Abs(c.Amount) < 0.01 {
		return fmt.Sprintf("%.4f %s", c.Amount, c.Currency)
	}
	return fmt.Sprintf("%.2f %s", c.Amount, c.Currency)
}

func formatUsage(u usageUpdate) string {
	s := "Context " + groupThousands(u.Used) + " / " + groupThousands(u.Size) + " tokens"
	if p, ok := contextPercent(u); ok {
		s += fmt.Sprintf(" (%d%%)", p)
	}
	if u.Cost != nil {
		s += " · " + formatCost(*u.Cost)
	}
	return s
}

func usageData(u usageUpdate) map[string]any {
	d := map[string]any{"used": u.Used, "size": u.Size}
	if p, ok := contextPercent(u); ok {
		d["percent"] = p
	}
	if u.Cost != nil {
		d["cost"] = map[string]any{"amount": u.Cost.Amount, "currency": u.Cost.Currency}
	}
	return d
}

// formatPlan is a plan as the markdown a task keeps it in: entries as a task
// list, ticked once completed, and a file plan as a link to it.
func formatPlan(p planContent) string {
	switch p.Type {
	case "file":
		return "[Plan](" + p.URI + ")"
	case "markdown":
		return p.Content
	}
	lines := make([]string, 0, len(p.Entries))
	for _, e := range p.Entries {
		box := "[ ]"
		if e.Status == "completed" {
			box = "[x]"
		}
		lines = append(lines, "- "+box+" "+e.Content)
	}
	return strings.Join(lines, "\n")
}
