// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// noAnswerAfter is how long a turn shows no sign of life before its agent is
// said not to answer.
const noAnswerAfter = 10 * time.Minute

// quietGap is how long a session may go unheard before what was said of it no
// longer counts: its machine slept, or lost the server, and nobody looked. A
// daemon speaks every 15 seconds.
const quietGap = 2 * time.Minute

// quietAgent is a workspace's agent that does not answer: its session, since
// when, and the ongoing tasks it is on, the one updated last first.
type quietAgent struct {
	session int64
	since   time.Time
	tasks   []int64
}

// noAnswer is, of the workspaces of these live sessions, those whose agent has
// shown no sign of life for noAnswerAfter, the longest quiet one of each.
// Nothing is said of one that waits for a person (a question in its terminal, a
// request still to answer, a usage limit), of one not heard of just now, nor of
// one with no task ongoing, nor after a failed read: silence is better than a
// false alarm. It is only said: nothing interrupts or stops an agent for it.
//
// A task is an agent's by the name it carries. One that names none may be any
// agent's: it counts as this one's only while the workspace runs no other.
func (c *controller) noAnswer(ctx context.Context, uid int64, turns []entity.AgentTurn) map[int64]quietAgent {
	now := time.Now()
	sessions := map[int64]int{}
	var candidates []entity.AgentTurn
	var ids []int64
	for _, s := range turns {
		sessions[s.WorkspaceID]++
		// Only Claude Code's screen is one that can be read for this.
		if s.Kind != entity.ClaudeCodeKind || s.QuietSince == nil || s.Asking || s.UsageLimited {
			continue
		}
		if s.HeardAt == nil || now.Sub(*s.HeardAt) > quietGap {
			continue
		}
		from := *s.QuietSince
		// The clock starts anew with the server, which heard nothing before.
		if from.Before(c.started) {
			from = c.started
		}
		if now.Sub(from) < noAnswerAfter {
			continue
		}
		s.QuietSince = &from
		if !slices.Contains(ids, s.WorkspaceID) {
			ids = append(ids, s.WorkspaceID)
		}
		candidates = append(candidates, s)
	}
	if len(candidates) == 0 {
		return nil
	}
	tasks, err := c.repository.ListOngoingAgentTasks(ctx, uid, ids)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents have a task; none is said not to answer")
		return nil
	}
	if len(tasks) == 0 {
		return nil
	}
	taskIDs := make([]int64, len(tasks))
	for i, t := range tasks {
		taskIDs[i] = t.ID
	}
	waiting, err := c.repository.TasksAwaitingAPerson(ctx, uid, taskIDs)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents wait for a person; none is said not to answer")
		return nil
	}
	quiet := map[int64]quietAgent{}
	for _, s := range candidates {
		var agentID int64
		if c.taskAgents != nil {
			agentID = c.taskAgents.AgentID(s.Agent)
		}
		var mine []int64
		asked := false
		for _, t := range tasks {
			if t.WorkspaceID != s.WorkspaceID || (t.AgentID != 0 && t.AgentID != agentID) {
				continue
			}
			// A request in a task naming none may be this agent's.
			asked = asked || slices.Contains(waiting, t.ID)
			if t.AgentID != 0 || sessions[s.WorkspaceID] == 1 {
				mine = append(mine, t.ID)
			}
		}
		if asked || len(mine) == 0 {
			continue
		}
		if q, ok := quiet[s.WorkspaceID]; ok && !s.QuietSince.Before(q.since) {
			continue
		}
		quiet[s.WorkspaceID] = quietAgent{session: s.SessionID, since: *s.QuietSince, tasks: mine}
	}
	return quiet
}

// RecordSessionActivity stores what a heartbeat said of each session's
// terminal, and names the workspaces to tell whether their agent answers: each
// that does not, and each just said to again.
func (c *controller) RecordSessionActivity(ctx context.Context, req entity.RecordSessionActivityRequest) (*entity.RecordSessionActivityResponse, error) {
	ids := make([]int64, len(req.Sessions))
	for i, s := range req.Sessions {
		ids[i] = s.SessionID
	}
	// Read before the write, which forgets since when a session was quiet.
	rows, readErr := c.repository.SessionsOnMachine(ctx, req.MachineID, ids)
	heardAt := make(map[int64]*time.Time, len(rows))
	for _, row := range rows {
		heardAt[row.ID] = row.HeardAt
	}
	said := slices.Clone(req.Sessions)
	for i, s := range said {
		at := heardAt[s.SessionID]
		said[i].Anew = at == nil || s.At.Sub(*at) > quietGap
	}
	if err := c.repository.RecordSessionActivity(ctx, req.MachineID, modelMapper.FromSessionActivityEntitiesToSessionActivityModels(said)); err != nil {
		return nil, err
	}
	rs := &entity.RecordSessionActivityResponse{}
	if readErr != nil {
		zlog.Warn().Err(readErr).Int64("machine_id", req.MachineID).Msg("[machine] could not read whether its agents answer")
		return rs, nil
	}
	tell := map[int64]bool{}
	var uid int64
	for _, row := range rows {
		uid = row.UserID
		if row.QuietSince != nil && time.Since(*row.QuietSince) >= noAnswerAfter {
			tell[row.WorkspaceID] = true
		}
	}
	if len(tell) == 0 {
		return rs, nil
	}
	// Decided from every live session: a workspace's quiet agent may be on
	// another machine than the one heard from.
	live, err := c.repository.ListLiveSessionsByUser(ctx, uid)
	if err != nil {
		zlog.Warn().Err(err).Int64("machine_id", req.MachineID).Msg("[machine] could not read whether its agents answer")
		return rs, nil
	}
	quiet := c.noAnswer(ctx, uid, modelMapper.FromSessionModelsToAgentTurnEntities(live))
	for ws := range tell {
		n := entity.NoAnswer{WorkspaceID: monoflake.ID(ws).String()}
		if q, ok := quiet[ws]; ok {
			n.SessionID, n.Since = monoflake.ID(q.session).String(), &q.since
			n.TaskIDs = base62IDs(q.tasks)
		}
		rs.NoAnswer = append(rs.NoAnswer, n)
	}
	return rs, nil
}

func base62IDs(ids []int64) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = monoflake.ID(id).String()
	}
	return out
}
