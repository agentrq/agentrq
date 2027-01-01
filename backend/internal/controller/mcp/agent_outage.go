// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/card"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// outageQuestion is what an agent is asked about a task its turn left ongoing,
// AgentRQ having been away during it.
const outageQuestion = "Status Check: Your turn on task %s has ended, but the task is still ongoing. AgentRQ could not be reached for a part of that turn, " +
	"so a call you made then, such as a reply or a status change, may not have arrived. " +
	"If the work is done, reply with the result unless the task shows it already, and mark the task completed. " +
	"If it is not, finish it, or reply what is missing and mark the task blocked."

// AskAfterOutage is that question, for the caller to put to the task's agent:
// false when the task is not left unfinished, or another server asks. It is
// marked as the task's running turn from here on, so one a kill cuts off before
// it is put is carried on as any turn is, and never asked a second time.
func (ps *WorkspaceServer) AskAfterOutage(ctx context.Context, taskID int64) (agentlink.CutTurn, string, bool) {
	if ps.agentSessions == nil || !ps.LeftUnfinished(ctx, taskID) {
		return agentlink.CutTurn{}, "", false
	}
	// With the poller's lock, so its hourly question is either on its way
	// already, for the caller to see, or an hour off.
	ps.pollMu.Lock()
	defer ps.pollMu.Unlock()
	at := time.Now().UTC().Truncate(time.Microsecond) // as every database keeps it
	ok, err := ps.agentSessions.StartQuestion(ctx, taskID, at)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not mark the question about a task left ongoing; it is not asked")
	}
	if err != nil || !ok {
		return agentlink.CutTurn{}, "", false
	}
	ps.lastUpdateCheckAt = time.Now()
	return agentlink.CutTurn{TaskID: taskID, StartedAt: at, PromptedAt: at, Asked: true}, fmt.Sprintf(outageQuestion, monoflake.ID(taskID).String()), true
}

// LeftUnfinished reports whether a task whose turn has ended is the agent's and
// ongoing, with nothing in it that waits: for the person, on a card or a
// question they have not written since, or for the agent, a message.
func (ps *WorkspaceServer) LeftUnfinished(ctx context.Context, taskID int64) bool {
	if ps.AccountClosed() || ps.writable(ctx) != nil {
		return false
	}
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read whether a task was left unfinished")
		return false
	}
	if t.Status != "ongoing" || t.Assignee != "agent" || len(waitingIn(t.Messages)) > 0 {
		return false
	}
	now, waits := time.Now(), false
	for _, m := range oldestFirst(t) {
		var meta map[string]any
		_ = json.Unmarshal(m.MetadataJSON, &meta)
		if card.Waits(meta, m.CreatedAt, now) {
			return false
		}
		if inConversation(m) {
			waits = m.Sender == "agent" && (waits || asksPerson(m))
		}
	}
	return !waits
}

var (
	// A question mark that ends a word, whatever markup or quote closes behind
	// it: not one in a link.
	questionMark = regexp.MustCompile("[?؟][\"'”’»)\\]*_~`]*(?:\\s|$)|？")
	// The button of a card whose click is the person's answer, not a link's.
	answerButton = regexp.MustCompile(`"action"\s*:\s*\{\s*"event"\s*:`)
)

// asksPerson reports whether an agent's message puts something to the person.
// Taken for a question by mistake, a task only waits for the hourly check.
func asksPerson(m entity.Message) bool {
	switch cardOf(m).Type {
	case card.Elicitation:
		return false // it has a status of its own
	case MessageTypeA2UI:
		if answerButton.Match(m.MetadataJSON) {
			return true
		}
	}
	return questionMark.MatchString(m.Text)
}
