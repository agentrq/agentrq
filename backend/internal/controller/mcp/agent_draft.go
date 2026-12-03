// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// StreamAgentDraft shows one frame of the answer a native agent is still
// writing to the pages open on its task, and keeps the draft in memory, so a
// page opened mid-turn starts from it. Nothing is stored: the turn's reply
// is, once, when the turn ends. A frame that does not follow the draft kept
// leaves it as it was; the next whole one replaces it.
func (ps *WorkspaceServer) StreamAgentDraft(_ context.Context, _ string, taskID int64, d agentlink.Draft) {
	if ps.isArchived() {
		return // its reply would be refused: no answer to show being written
	}
	ps.agentDraftsMu.Lock()
	draft, ok := ps.agentDrafts[taskID]
	switch {
	case d.Full:
		draft = agentlink.DraftSnapshot{Turn: d.Turn, Text: d.Text}
	case ok && draft.Turn == d.Turn && d.Offset == len(draft.Text):
		draft.Text += d.Text
	}
	if draft.Turn == d.Turn {
		draft.Thought = d.Thought
		ps.agentDrafts[taskID] = draft
	}
	ps.agentDraftsMu.Unlock()

	ps.publishAgentDraft(taskID, map[string]any{
		"turn": d.Turn, "offset": d.Offset, "text": d.Text, "full": d.Full, "thought": d.Thought,
	})
}

// AgentDraft is the answer the agent is writing for a task, nil when none is.
func (ps *WorkspaceServer) AgentDraft(taskID int64) *agentlink.DraftSnapshot {
	ps.agentDraftsMu.Lock()
	defer ps.agentDraftsMu.Unlock()
	draft, ok := ps.agentDrafts[taskID]
	if !ok {
		return nil
	}
	return &draft
}

// dropAgentDraft forgets a task's draft at its turn's end, after the reply
// was posted, and tells the pages it is over.
func (ps *WorkspaceServer) dropAgentDraft(taskID int64) {
	ps.agentDraftsMu.Lock()
	_, ok := ps.agentDrafts[taskID]
	delete(ps.agentDrafts, taskID)
	ps.agentDraftsMu.Unlock()
	if ok {
		ps.publishAgentDraft(taskID, map[string]any{"done": true})
	}
}

func (ps *WorkspaceServer) publishAgentDraft(taskID int64, payload map[string]any) {
	payload["taskId"] = monoflake.ID(taskID).String()
	payload["workspaceId"] = monoflake.ID(ps.workspaceID).String()
	ps.bus.PublishTransient(ps.workspaceID, ps.userID, eventbus.Event{Type: "agent.draft", Payload: payload})
}
