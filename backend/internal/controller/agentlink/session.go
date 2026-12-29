// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agentlink

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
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
	PromptedAt  time.Time // when its message was sent to the agent, having waited behind another turn; zero when not known
	Asked       bool      // it is the server's question after an outage, whose end asks no other
}

// MarkedTurn is a turn marked in a workspace, and the agent it is marked for.
type MarkedTurn struct {
	Turn    CutTurn
	AgentID int64
}

// Since is when the prompt the agent is working on was sent: what the task
// shows from before is another turn's.
func (t CutTurn) Since() time.Time {
	since := t.StartedAt
	for _, at := range []time.Time{t.PromptedAt, t.CarriedOnAt} {
		if at.After(since) {
			since = at
		}
	}
	return since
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
	TurnMine   TurnHolder = iota // still the caller's
	TurnOver                     // not marked any more: over, or a later turn is
	TurnOthers                   // this turn, taken over or carried on by another
	TurnUnread                   // the database did not say
)

// ErrMaybeTaken is a take-over whose write failed: the turn may be the link's.
var ErrMaybeTaken = errors.New("could not take a running turn over")

// TakenTurn is what a task already shows of a turn taken over while it runs,
// so that nothing the agent said before is written a second time.
type TakenTurn struct {
	Turn  CutTurn                // as it is counted now
	Calls map[string][]TakenCall // by the agent's id for the call, oldest first: some agents use one twice
	Said  []TelemetryReport      // its reasoning and notices
	Asked map[string]bool        // what a card asked about, as "<session id>:<call id>"
}

// maxCallID is the most characters of a call's id its row holds.
const maxCallID = 255

// CallKey is what a call's row is filed and found under: the agent's id for the
// call, or its hash when the id is too long to keep. Cut short, it could be
// another call's.
func CallKey(id string) string { return callKey(id, maxCallID) }

// askMark is how long the part of a RequestCallID is that says what is asked,
// which comes after asksPart.
const (
	askMark  = 16
	asksPart = "#asks:"
)

// RequestCallID is CallKey for a request made under the id of a call that
// another request asked about first: asks, of askMark characters, says what
// this one asks. With "" it is what those of one call begin with.
func RequestCallID(id, asks string) string {
	return callKey(id, maxCallID-askMark-len(asksPart)) + asksPart + asks
}

func callKey(id string, most int) string {
	if utf8.RuneCountInString(id) <= most {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// TakenCall is a tool call's row.
type TakenCall struct {
	Row    int64
	Status string
	// As stored, where a long name or input is cut.
	ToolName, Description, InputPreview string
}

// Records reports whether the row is one that recorded r.
func (c TakenCall) Records(r ToolCall) bool {
	begins, cut := strings.CutSuffix(c.InputPreview, "…")
	return c.Description == r.Description && strings.HasPrefix(r.ToolName, c.ToolName) &&
		(c.InputPreview == r.InputPreview || cut && strings.HasPrefix(r.InputPreview, begins))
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
	ID          int64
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

// Denial is a command somebody said no to, which the agent is told of.
type Denial struct {
	Command string
	By      string // the desktop extension that decided, "" for the person
}
