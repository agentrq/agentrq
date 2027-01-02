// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// followUpHeader opens the follow-ups a supervisor posted to a task, which go
// before its body: an agent handed a reopened task, often on a cleared
// context, would otherwise redo the body and never see what was asked next.
const followUpHeader = "Follow-up from supervisor (do this; the original task is below for context):"

// addedMessagesHeader opens what a person wrote in a task nobody has started.
const addedMessagesHeader = "The person has added these messages to the task since%s. Work the details below with them in mind:"

// newMessagesHeader opens what a person wrote since the agent last did, for
// the same reason: without it a finished task is done a second time.
const newMessagesHeader = "This task was worked on before. What to do now is in the person's new messages here%s: " +
	"work those, not the task's details below, which are only for context. Do not start the details over."

// followUpBlock is t's follow-ups and, for a task to be started again, the
// messages new to its agent, oldest first, as a line block to put after its
// ID, or "" when it has none. Those messages are returned too, for the caller
// to say that the agent has them. t's messages are read when it holds none: a
// listed or dequeued task comes without them, and once mapped to an entity an
// empty list cannot tell that from a task that has none.
func (ps *WorkspaceServer) followUpBlock(ctx context.Context, t entity.Task) (block string, news []entity.Message) {
	msgs := t.Messages
	if len(msgs) == 0 && ps.getTask != nil {
		if full, err := ps.getTask(ctx, t.ID); err == nil {
			msgs = full.Messages
		}
	}
	followUps := followUpsIn(msgs)
	if t.Status != "notstarted" {
		return followUpText(followUps), nil
	}
	// One sent again waits: offered with its task, it is not handed over too.
	ps.given(context.WithoutCancel(ctx), t.ID, waitingIn(followUps))
	news, worked := newMessagesIn(msgs)
	return followUpText(followUps) + newMessagesText(news, worked), news
}

// Brief is what goes before a task's body when an agent is handed it, and the
// files of the messages in it. What carries it is sent under the ctx returned,
// which says that the agent has those messages.
func (ps *WorkspaceServer) Brief(ctx context.Context, t entity.Task) (_ context.Context, block string, files []entity.Attachment) {
	block, news := ps.followUpBlock(ctx, t)
	for _, m := range news {
		files = append(files, m.Attachments...)
	}
	return offering(agentlink.WithMessages(ctx, waitingIn(news)...), news), block, files
}

// newMessagesIn is the person's messages the agent has not answered, the
// oldest first: those that wait, and, as one sent to a queued task does not
// and an offer is repeated, all since the agent's last word or a follow-up.
// It reports whether an agent has worked on the task before.
func newMessagesIn(msgs []entity.Message) (news []entity.Message, worked bool) {
	msgs = slices.SortedFunc(slices.Values(msgs), func(a, b entity.Message) int { return cmp.Compare(a.ID, b.ID) })
	last := -1
	for i, m := range msgs {
		worked = worked || m.Sender == "agent" || m.WaitsForAgent
		if m.Sender == "agent" && inConversation(m) || crud.IsFollowUp(m) {
			last = i
		}
	}
	for i, m := range msgs {
		if m.Sender == "human" && !m.NotDelivered && !crud.IsFollowUp(m) && !isHandOff(m) && (i > last || m.WaitsForAgent) {
			news = append(news, m)
		}
	}
	return news, worked
}

// isHandOff is whether a message is the divider of a hand-off, which the
// server writes in the person's name.
func isHandOff(m entity.Message) bool {
	var meta struct {
		Type string `json:"type"`
	}
	return json.Unmarshal(m.MetadataJSON, &meta) == nil && meta.Type == crud.MessageTypeAgentHandoff
}

func newMessagesText(news []entity.Message, worked bool) string {
	if len(news) == 0 {
		return ""
	}
	left := ""
	if n := len(news) - carryOnMessages; n > 0 {
		news = news[n:]
		left = fmt.Sprintf(" (%d older ones are left out: read the task's conversation for them)", n)
	}
	header := addedMessagesHeader
	if worked {
		header = newMessagesHeader
	}
	return "\n" + fmt.Sprintf(header, left) + "\n" + promptMessages(news)
}

// followUpsIn is the follow-ups among msgs, the oldest first.
func followUpsIn(msgs []entity.Message) []entity.Message {
	var followUps []entity.Message
	for _, m := range msgs {
		if crud.IsFollowUp(m) && !m.NotDelivered { // a Stop holds it
			followUps = append(followUps, m)
		}
	}
	sort.Slice(followUps, func(i, j int) bool { return followUps[i].ID < followUps[j].ID })
	return followUps
}

func followUpText(followUps []entity.Message) string {
	if len(followUps) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n" + followUpHeader)
	for _, m := range followUps {
		sb.WriteString("\n" + m.Text)
	}
	return sb.String()
}
