// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"strconv"
	"time"
)

// Session is the agent session a task last ran on: enough for the same agent
// to take the conversation up again, and to put it back on the model and
// reasoning level the task was using.
type Session struct {
	Agent     string
	SessionID string
	Model     string
	Effort    string
}

// CutTurn is a turn that was cut off before it could end, or one still
// running: its task, how many times it was handed back to the agent, and when
// it last was.
type CutTurn struct {
	TaskID      int64
	StartedAt   time.Time // when its message was handed over
	CarryOns    int
	CarriedOnAt time.Time
}

// Token names the prompt the agent is working on, for a bridge to offer the turn
// by: a carry-on prompts it again, and makes it another; being taken over does
// not, so a take-over the bridge never heard of costs nothing.
func (t CutTurn) Token() string {
	carried := int64(0)
	if !t.CarriedOnAt.IsZero() {
		carried = t.CarriedOnAt.UnixMicro()
	}
	return strconv.FormatInt(t.StartedAt.UnixMicro(), 10) + "." + strconv.FormatInt(carried, 10)
}

// Held reports whether now, the turn marked on the same task, is still this
// one as its holder has it: neither carried on nor taken over since.
func (t CutTurn) Held(now CutTurn) bool {
	return t.Token() == now.Token() && t.CarryOns == now.CarryOns
}

// TurnHolder is who a turn is marked as run by.
type TurnHolder int

const (
	TurnMine   TurnHolder = iota // still the caller's, or nobody can say
	TurnOver                     // no turn is marked
	TurnOthers                   // another turn, or this one taken over or carried on
)

// TakenTurn is what a task already shows of a turn taken over while it runs,
// so that nothing the agent said before is written a second time.
type TakenTurn struct {
	Turn  CutTurn                // as it is counted now
	Calls map[string][]TakenCall // by the agent's id for the call, oldest first: some agents use one twice
	Said  []TelemetryReport      // its reasoning and notices
}

// TakenCall is a tool call's row.
type TakenCall struct {
	Row    int64
	Status string
}

// TakenQuestion is the card of a question asked before its turn was taken over:
// still open, or with the answer given meanwhile.
type TakenQuestion struct {
	MessageID int64
	ID        string
	ExpiresAt time.Time
	Answer    *Answer // nil while it is open
}

// Message is what a person wrote in a task.
type Message struct {
	Text        string // with its files listed
	At          time.Time
	Attachments []Attachment
}

// Choice is the model and reasoning level a task was created to run on, ""
// for no choice of one.
type Choice struct {
	Model  string
	Effort string
	Mode   string
}

// The states a task's session reports while it is being taken up again: by a
// restore after a reconnect, or by a restart onto a new model or level.
const (
	SessionResuming = "resuming"
	SessionReady    = "ready"
)

// NotePrefix starts every note a link posts as the agent, about a turn that
// did not end as it should. The page knows a note by it too.
const NotePrefix = "⚠️ The agent "
