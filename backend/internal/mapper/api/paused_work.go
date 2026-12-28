// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

func fromAutomationEntitiesToView(as []entity.Automation) []view.Automation {
	id := func(n int64) string {
		if n == 0 {
			return ""
		}
		return monoflake.ID(n).String()
	}
	person := func(p entity.PausedTaskPerson) *view.PausedTaskPerson {
		v := fromPausedTaskPersonEntityToView(p)
		return &v
	}
	out := []view.Automation{}
	for _, a := range as {
		v := view.Automation{ID: id(a.ID), Kind: a.Kind, Title: a.Title, WorkspaceID: id(a.WorkspaceID), EventID: id(a.EventID),
			EventName: a.EventName, WorkflowID: id(a.WorkflowID), WorkflowName: a.WorkflowName, CronSchedule: a.CronSchedule}
		if !a.PausedAt.IsZero() {
			v.PausedAt, v.MadeBy, v.ChangedBy = &a.PausedAt, person(a.MadeBy), person(a.ChangedBy)
		}
		out = append(out, v)
	}
	return out
}

func FromListPausedWorkResponseEntityToHTTPResponse(rs *entity.ListPausedWorkResponse) []byte {
	out := view.ListPausedWorkResponse{
		Paused: fromAutomationEntitiesToView(rs.Paused), Total: rs.Total, AgentMade: fromAutomationEntitiesToView(rs.AgentMade),
		Hooks: []view.HookAddress{}, SlackChannels: []view.SlackChannel{}, LeftUserIDs: []string{},
	}
	for _, h := range rs.Hooks {
		out.Hooks = append(out.Hooks, view.HookAddress{ID: monoflake.ID(h.ID).String(), Name: h.Name, Enabled: h.Enabled})
	}
	for _, s := range rs.SlackChannels {
		out.SlackChannels = append(out.SlackChannels, view.SlackChannel{WorkspaceID: monoflake.ID(s.WorkspaceID).String(), Name: s.Name})
	}
	for _, id := range rs.LeftUserIDs {
		out.LeftUserIDs = append(out.LeftUserIDs, monoflake.ID(id).String())
	}
	b, _ := json.Marshal(out)
	return b
}

// FromHTTPRequestToStartPausedWorkRequestEntity is nil for a body that names
// nothing and does not ask for all, or does both.
func FromHTTPRequestToStartPausedWorkRequestEntity(c fiber.Ctx) *entity.StartPausedWorkRequest {
	var body view.StartPausedWorkRequest
	if err := json.Unmarshal(c.BodyRaw(), &body); err != nil || body.All == (len(body.TriggerIDs)+len(body.StepIDs) > 0) {
		return nil
	}
	rq := &entity.StartPausedWorkRequest{All: body.All}
	for _, list := range []struct {
		from []string
		to   *[]int64
	}{{body.TriggerIDs, &rq.TriggerIDs}, {body.StepIDs, &rq.StepIDs}} {
		for _, s := range list.from {
			id := monoflake.IDFromBase62(s).Int64()
			if id <= 0 {
				return nil
			}
			*list.to = append(*list.to, id)
		}
	}
	return rq
}

func FromStartPausedWorkResponseEntityToHTTPResponse(rs *entity.StartPausedWorkResponse) []byte {
	out := view.StartPausedWorkResponse{Started: []string{}}
	for _, ids := range [][]int64{rs.TriggerIDs, rs.StepIDs} {
		for _, id := range ids {
			out.Started = append(out.Started, monoflake.ID(id).String())
		}
	}
	b, _ := json.Marshal(out)
	return b
}
