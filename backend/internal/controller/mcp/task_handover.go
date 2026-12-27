// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// A task not yet started is handed to each connection once: a second copy waits
// in the agent's queue and runs as a turn of its own. A native link says what it
// holds; an MCP session has it once it answers a ping on the stream it went out
// on. One that cannot be told to have it is given it again.

// startHandOver claims a task not yet started, unless it is being handed over
// now, and returns what ends the claim. One the poller would not offer again
// never gives way to another, so is not claimed.
func (ps *WorkspaceServer) startHandOver(taskID int64) (done func(), ok bool) {
	ps.handedMu.Lock()
	defer ps.handedMu.Unlock()
	if _, busy := ps.handing[taskID]; busy {
		return nil, false
	}
	if ps.handing == nil {
		ps.handing = map[int64]struct{}{}
	}
	ps.handing[taskID] = struct{}{}
	return func() {
		ps.handedMu.Lock()
		defer ps.handedMu.Unlock()
		delete(ps.handing, taskID)
	}, true
}

// toHandOver reports whether a hand-over is still needed, with the task's row.
// Outside the lock: it reads the task.
func (ps *WorkspaceServer) toHandOver(ctx context.Context, taskID int64, status string) (row entity.Task, needed bool) {
	if ps.getTask != nil {
		t, err := ps.taskRow(ctx, taskID)
		// One that cannot be read is handed over as it came.
		if errors.Is(err, entity.ErrNotFound) || err == nil && !stands(t, status) {
			return t, false
		}
		row = t
	}
	return row, status != "notstarted" || !slices.ContainsFunc(ps.agentLinks(), func(l agentlink.Link) bool { return l.Pending(taskID) })
}

// stands reports whether a task handed over at status is still the agent's to
// start: not closed, taken by the person, stopped or made a schedule since.
func stands(t entity.Task, status string) bool {
	if t.Assignee == "human" || isClosed(t) {
		return false
	}
	if t.Status == "cron" && status != "cron" {
		return false
	}
	return status != "notstarted" || t.Status != "blocked"
}

// TaskStillStands is asked by a native link before a task that waited in its
// queue is started. True when the task cannot be read.
func (ps *WorkspaceServer) TaskStillStands(ctx context.Context, taskID int64, status string) bool {
	t, err := ps.getTask(ctx, taskID)
	if err != nil {
		return !errors.Is(err, entity.ErrNotFound)
	}
	return stands(t, status)
}

// handedOn is one hand-over a session had. One with another brief since is
// another hand-over.
type handedOn struct {
	stream uint64
	brief  string
}

func (ps *WorkspaceServer) wasHanded(taskID int64, sessID string, stream uint64, brief string) bool {
	ps.handedMu.Lock()
	defer ps.handedMu.Unlock()
	was, ok := ps.handed[taskID][sessID]
	return ok && was == handedOn{stream, brief}
}

func (ps *WorkspaceServer) noteHanded(taskID int64, sessID string, stream uint64, brief string) {
	ps.handedMu.Lock()
	defer ps.handedMu.Unlock()
	if ps.handed == nil {
		ps.handed = map[int64]map[string]handedOn{}
	}
	if ps.handed[taskID] == nil {
		ps.handed[taskID] = map[string]handedOn{}
	}
	ps.handed[taskID][sessID] = handedOn{stream, brief}
}

// forgetHanded has a task handed over again, to every session.
func (ps *WorkspaceServer) forgetHanded(taskID int64) {
	ps.handedMu.Lock()
	defer ps.handedMu.Unlock()
	delete(ps.handed, taskID)
}

// forgetHandedOn forgets the hand-over a session had on one stream, leaving a
// later one.
func (ps *WorkspaceServer) forgetHandedOn(taskID int64, sessID string, stream uint64) {
	ps.handedMu.Lock()
	defer ps.handedMu.Unlock()
	if ps.handed[taskID][sessID].stream == stream {
		delete(ps.handed[taskID], sessID)
	}
}

// forgetCleared is for Claude Code's context just cleared: what was in it is
// gone. /clear reaches no other agent; a session not named may be Claude Code.
func (ps *WorkspaceServer) forgetCleared() {
	ps.handedMu.Lock()
	var sessions []string
	for _, to := range ps.handed {
		sessions = slices.AppendSeq(sessions, maps.Keys(to))
	}
	ps.handedMu.Unlock()
	for _, sessID := range sessions {
		if name := launchName(ps.sessionClient(sessID)); name != "" && name != claudeCodeAgent {
			continue
		}
		ps.handedMu.Lock()
		for _, to := range ps.handed {
			delete(to, sessID)
		}
		ps.handedMu.Unlock()
	}
}

// GetEventFunc reads an event of the account's.
type GetEventFunc func(ctx context.Context, req entity.GetEventRequest) (*entity.GetEventResponse, error)

// SetEvents gives the server where to read a task's event. Called before the
// server is handed out, never after.
func (ps *WorkspaceServer) SetEvents(get GetEventFunc) { ps.getEvent = get }

// eventStep is the event to publish when the task is done, for a hand-over
// whose content does not say.
func (ps *WorkspaceServer) eventStep(ctx context.Context, t entity.Task, content string) string {
	if ps.getEvent == nil || t.EventID == 0 || eventinstruction.In(content) {
		return ""
	}
	rs, err := ps.getEvent(ctx, entity.GetEventRequest{ID: t.EventID, UserID: ps.userID})
	if err != nil {
		zlog.Warn().Err(err).Int64("event_id", t.EventID).Int64("task_id", t.ID).Msg("could not read a task's event")
		return ""
	}
	return eventinstruction.Build(eventinstruction.Params{
		EventName: rs.Event.Name, TaskID: monoflake.ID(t.ID).String(), PayloadGuidelines: rs.Event.PayloadGuidelines,
	})
}
