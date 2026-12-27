// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// An agent whose only no is to end its turn is stopped by the person's Deny.
// The task says so, and keeps the command for what the agent is told next.

// metadataDeniedCommand marks the note of such a turn with its command.
const metadataDeniedCommand = "deniedCommand"

// deniedCommandRunes is how much of a command the next prompt quotes.
const deniedCommandRunes = 2000

// DeniedCommand is the command of the last approval answered in a turn of the
// task's started at since, when that answer was a person's no; "" for any
// other turn. A no of the server's own, to a call of a task that was closed,
// moved or archived, is nobody's.
func (ps *WorkspaceServer) DeniedCommand(ctx context.Context, taskID int64, since time.Time) string {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task for its turn's denied command")
		return ""
	}
	if isClosed(t) {
		return "" // the person is done with it
	}
	var last cardMetadata
	var at time.Time
	for _, m := range t.Messages {
		c := cardOf(m)
		if c.Type != messageTypePermission || !nativeRequest(c.RequestID) || m.CreatedAt.Before(since.Truncate(time.Microsecond)) {
			continue
		}
		answered := c.AnsweredAt
		if answered.IsZero() {
			answered = cmp.Or(c.HadAt, m.CreatedAt)
		}
		if (c.Status == "deny" || permits(c.Status)) && !answered.Before(at) {
			last, at = c, answered
		}
	}
	if last.Status != "deny" || last.TaskClosed != "" {
		return ""
	}
	return firstRunes(cmp.Or(last.Description, last.ToolName), deniedCommandRunes)
}

// PostDeniedNote posts the note of a turn the agent ended over the person's
// no, which keeps the command.
func (ps *WorkspaceServer) PostDeniedNote(ctx context.Context, linkID string, taskID int64, note, command string) error {
	if ps.writable(ctx) != nil {
		return ErrWorkspaceArchived
	}
	_, err := ps.reply(ps.linkTaskAgentContext(ctx, linkID), monoflake.ID(taskID).String(), note, nil, map[string]any{metadataDeniedCommand: command})
	return err
}

// StoppedOnDeny is that command while no agent has written in the task since
// the note; "" for none. What a turn reports of itself is not writing.
func (ps *WorkspaceServer) StoppedOnDeny(ctx context.Context, taskID int64) string {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task for its denied command")
		return ""
	}
	slices.SortFunc(t.Messages, func(a, b entity.Message) int { return cmp.Compare(b.ID, a.ID) }) // newest first
	for _, m := range t.Messages {
		if m.Sender != "agent" {
			continue
		}
		var meta struct {
			Type          string `json:"type"`
			DeniedCommand string `json:"deniedCommand"`
		}
		_ = json.Unmarshal(m.MetadataJSON, &meta)
		switch meta.Type {
		case MessageTypeAgentUsage, MessageTypeAgentThought, MessageTypeAgentNotice:
			continue
		}
		return meta.DeniedCommand
	}
	return ""
}
