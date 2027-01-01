// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"sort"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// followUpHeader opens the follow-ups a supervisor posted to a task, which go
// before its body: an agent handed a reopened task, often on a cleared
// context, would otherwise redo the body and never see what was asked next.
const followUpHeader = "Follow-up from supervisor (do this; the original task is below for context):"

// followUpBlock is t's follow-ups, oldest first, as a line block to put after
// its ID, or "" when it has none. t's messages are read when it holds none: a
// listed or dequeued task comes without them, and once mapped to an entity an
// empty list cannot tell that from a task that has none.
func (ps *WorkspaceServer) followUpBlock(ctx context.Context, t entity.Task) string {
	msgs := t.Messages
	if len(msgs) == 0 && ps.getTask != nil {
		if full, err := ps.getTask(ctx, t.ID); err == nil {
			msgs = full.Messages
		}
	}
	followUps := followUpsIn(msgs)
	// One sent again waits: offered with its task, it is not handed over too.
	if t.Status == "notstarted" {
		ps.given(context.WithoutCancel(ctx), t.ID, waitingIn(followUps))
	}
	return followUpText(followUps)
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
