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
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// An agent whose only no is to end its turn is stopped by the person's Deny.
// The task says so, and keeps the command for what the agent is told next.

// metadataDeniedCommand marks the note of such a turn with its command.
const metadataDeniedCommand = "deniedCommand"

// metadataDeniedBy is the desktop extension that said no, "" for the person.
const metadataDeniedBy = "deniedBy"

// deniedCommandRunes is how much of a command the next prompt quotes.
const deniedCommandRunes = 2000

// SetDenyBlock is where BlockAfterDeny writes.
func (ps *WorkspaceServer) SetDenyBlock(fn func(ctx context.Context, taskID int64, since time.Time, except []int64) (bool, error)) {
	ps.blockAfterDeny = fn
}

// BlockAfterDeny moves the task to blocked, only while it is still the agent's
// and ongoing, its workspace is not archived, and the person has written
// nothing since since but the messages in except. One conditional write, since
// each of those can change while the turn ends.
func (ps *WorkspaceServer) BlockAfterDeny(ctx context.Context, linkID string, taskID int64, since time.Time, except []int64) (bool, error) {
	if ps.blockAfterDeny == nil {
		return false, nil
	}
	return ps.blockAfterDeny(ps.linkTaskAgentContext(ctx, linkID), taskID, since, except)
}

// DeniedCommand is the command of the last approval answered in a turn of the
// task's prompted at since, when that answer was a no, of the person's or of a
// desktop extension; zero for any other turn. A no of the server's own, to a
// call of a task that was closed, moved or archived, is nobody's.
func (ps *WorkspaceServer) DeniedCommand(ctx context.Context, taskID int64, since time.Time) agentlink.Denial {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task for its turn's denied command")
		return agentlink.Denial{}
	}
	if isClosed(t) {
		return agentlink.Denial{} // the person is done with it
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
		return agentlink.Denial{}
	}
	return agentlink.Denial{Command: firstRunes(commandOf(last), deniedCommandRunes), By: last.DecidedBy}
}

// commandOf is what a card's call was to run: the command in its input, since
// a title can be the tool's name alone, or else that title, with the input
// when it says no more than the name.
func commandOf(c cardMetadata) string {
	var input struct {
		Command any `json:"command"`
		Cmd     any `json:"cmd"`
	}
	_ = json.Unmarshal([]byte(c.InputPreview), &input) // one cut short is no JSON
	for _, v := range []any{input.Command, input.Cmd} {
		switch v := v.(type) {
		case string:
			if v != "" {
				return v
			}
		case []any:
			if len(v) > 0 {
				return strings.TrimSuffix(fmt.Sprintln(v...), "\n")
			}
		}
	}
	if (c.Description == "" || c.Description == c.ToolName) && c.InputPreview != "" && c.InputPreview != "{}" {
		return strings.TrimSpace(c.ToolName + " " + c.InputPreview)
	}
	return cmp.Or(c.Description, c.ToolName)
}

// PostDeniedNote posts the note of a turn the agent ended over the person's
// no, which keeps the command.
func (ps *WorkspaceServer) PostDeniedNote(ctx context.Context, linkID string, taskID int64, note string, denial agentlink.Denial) error {
	if ps.writable(ctx) != nil {
		return ErrWorkspaceArchived
	}
	_, err := ps.reply(ps.linkTaskAgentContext(ctx, linkID), monoflake.ID(taskID).String(), note, nil, map[string]any{metadataDeniedCommand: denial.Command, metadataDeniedBy: denial.By})
	return err
}

// StoppedOnDeny is that command, and its note, while the agent has not been
// told of it; "" for none. The newest note is the one that counts.
func (ps *WorkspaceServer) StoppedOnDeny(ctx context.Context, taskID int64) (agentlink.Denial, int64) {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not read the task for its denied command")
		return agentlink.Denial{}, 0
	}
	slices.SortFunc(t.Messages, func(a, b entity.Message) int { return cmp.Compare(b.ID, a.ID) }) // newest first
	for _, m := range t.Messages {
		var meta struct {
			DeniedCommand *string `json:"deniedCommand"`
			DeniedBy      string  `json:"deniedBy"`
		}
		_ = json.Unmarshal(m.MetadataJSON, &meta)
		if meta.DeniedCommand != nil {
			if *meta.DeniedCommand == "" {
				break
			}
			return agentlink.Denial{Command: *meta.DeniedCommand, By: meta.DeniedBy}, m.ID
		}
	}
	return agentlink.Denial{}, 0
}

// SetDenyTold is where ToldOfDeny writes.
func (ps *WorkspaceServer) SetDenyTold(fn func(ctx context.Context, taskID, messageID int64, field string) error) {
	ps.emptyField = fn
}

// ToldOfDeny empties the note's command: the agent has been told of it. Not on
// a task moved since to another workspace, whose agent has not been, nor in an
// archived one; the write checks both.
func (ps *WorkspaceServer) ToldOfDeny(ctx context.Context, taskID, note int64) {
	if ps.emptyField == nil {
		return
	}
	if err := ps.emptyField(ctx, taskID, note, metadataDeniedCommand); err != nil {
		zlog.Warn().Err(err).Int64("task_id", taskID).Msg("could not mark a denied command as told: it is told again")
	}
}
