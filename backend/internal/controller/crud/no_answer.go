// Copyright 2026 Contextual, Inc. https://agentrq.com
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

// quietAgent is a workspace's agent that does not answer: its session, and
// since when.
type quietAgent struct {
	session int64
	since   time.Time
}

// noAnswer is, of the workspaces of these live sessions, those whose agent has
// shown no sign of life for noAnswerAfter, the longest quiet one of each. Nothing is said of
// one that waits for a person (a question in its terminal, a request still to
// answer, a usage limit), nor of one with no task ongoing, nor after a failed
// read: silence is better than a false alarm. It is only said: nothing
// interrupts or stops an agent for it.
func (c *controller) noAnswer(ctx context.Context, uid int64, turns []entity.AgentTurn) map[int64]quietAgent {
	now := time.Now()
	quiet := map[int64]quietAgent{}
	var ids []int64
	for _, s := range turns {
		if s.QuietSince == nil || s.Asking || s.UsageLimited {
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
		if q, ok := quiet[s.WorkspaceID]; !ok {
			ids = append(ids, s.WorkspaceID)
		} else if !from.Before(q.since) {
			continue
		}
		quiet[s.WorkspaceID] = quietAgent{session: s.SessionID, since: from}
	}
	if len(ids) == 0 {
		return nil
	}
	tasks, err := c.repository.LatestOngoingAgentTasks(ctx, uid)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents have a task; none is said not to answer")
		return nil
	}
	waiting, err := c.repository.WorkspacesAwaitingAPerson(ctx, uid, ids)
	if err != nil {
		zlog.Warn().Err(err).Msg("could not read which agents wait for a person; none is said not to answer")
		return nil
	}
	for _, id := range ids {
		if _, has := tasks[id]; !has || slices.Contains(waiting, id) {
			delete(quiet, id)
		}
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
	if err := c.repository.RecordSessionActivity(ctx, req.MachineID, modelMapper.FromSessionActivityEntitiesToSessionActivityModels(req.Sessions)); err != nil {
		return nil, err
	}
	rs := &entity.RecordSessionActivityResponse{}
	if readErr != nil {
		zlog.Warn().Err(readErr).Int64("machine_id", req.MachineID).Msg("[machine] could not read whether its agents answer")
		return rs, nil
	}
	turns := modelMapper.FromSessionModelsToAgentTurnEntities(rows)
	heard := make(map[int64]entity.SessionActivity, len(req.Sessions))
	for _, s := range req.Sessions {
		heard[s.SessionID] = s
	}
	tell := map[int64]bool{}
	var uid int64
	for i := range turns {
		row, said := &turns[i], heard[turns[i].SessionID]
		uid = row.UserID
		if row.QuietSince != nil && time.Since(*row.QuietSince) >= noAnswerAfter {
			tell[row.WorkspaceID] = true
		}
		switch {
		case !said.Quiet:
			row.QuietSince = nil
		case row.QuietSince == nil:
			row.QuietSince = &said.At
		}
		row.UsageLimited = said.UsageLimited
	}
	quiet := c.noAnswer(ctx, uid, turns)
	for ws := range quiet {
		tell[ws] = true
	}
	for ws := range tell {
		n := entity.NoAnswer{WorkspaceID: monoflake.ID(ws).String()}
		if q, ok := quiet[ws]; ok {
			n.SessionID, n.Since = monoflake.ID(q.session).String(), &q.since
		}
		rs.NoAnswer = append(rs.NoAnswer, n)
	}
	return rs, nil
}
