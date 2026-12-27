// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/eventinstruction"
	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"
)

// GetEventFunc reads an event of the account's.
type GetEventFunc func(ctx context.Context, req entity.GetEventRequest) (*entity.GetEventResponse, error)

// SetEvents gives the server where to read a task's event. Called before the
// server is handed out, never after.
func (ps *WorkspaceServer) SetEvents(get GetEventFunc) { ps.getEvent = get }

// eventStep is the event to publish when the task is done, for an offer of a
// task whose body does not say: the push made at creation adds it, and the
// offer may be the one the agent keeps.
func (ps *WorkspaceServer) eventStep(ctx context.Context, t entity.Task) string {
	if ps.getEvent == nil || t.EventID == 0 || eventinstruction.In(t.Body) {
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
