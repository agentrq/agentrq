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

func fromPausedTaskPersonEntityToView(p entity.PausedTaskPerson) view.PausedTaskPerson {
	if p.ID == 0 {
		return view.PausedTaskPerson{}
	}
	return view.PausedTaskPerson{ID: monoflake.ID(p.ID).String(), Name: p.Name, Email: p.Email}
}

func FromListPausedTasksResponseEntityToHTTPResponse(rs *entity.ListPausedTasksResponse) []byte {
	out := view.ListPausedTasksResponse{Tasks: []view.PausedTask{}, Total: rs.Total}
	for _, t := range rs.Tasks {
		out.Tasks = append(out.Tasks, view.PausedTask{
			ID: monoflake.ID(t.Task.ID).String(), WorkspaceID: monoflake.ID(t.Task.WorkspaceID).String(), Title: t.Task.Title,
			CronSchedule: t.Task.CronSchedule, CreatedAt: t.Task.CreatedAt, PausedAt: t.Task.UpdatedAt,
			MadeBy: fromPausedTaskPersonEntityToView(t.MadeBy), ChangedBy: fromPausedTaskPersonEntityToView(t.ChangedBy),
		})
	}
	b, _ := json.Marshal(out)
	return b
}

// FromHTTPRequestToStartPausedTasksRequestEntity is nil for a body that names
// no task and does not ask for all.
func FromHTTPRequestToStartPausedTasksRequestEntity(c fiber.Ctx) *entity.StartPausedTasksRequest {
	var body view.StartPausedTasksRequest
	if err := json.Unmarshal(c.BodyRaw(), &body); err != nil || body.All == (len(body.TaskIDs) > 0) {
		return nil
	}
	rq := &entity.StartPausedTasksRequest{All: body.All}
	for _, id := range body.TaskIDs {
		taskID := monoflake.IDFromBase62(id).Int64()
		if taskID == 0 {
			return nil
		}
		rq.TaskIDs = append(rq.TaskIDs, taskID)
	}
	return rq
}

func FromStartPausedTasksResponseEntityToHTTPResponse(rs *entity.StartPausedTasksResponse) []byte {
	out := view.StartPausedTasksResponse{Started: []string{}}
	for _, t := range rs.Tasks {
		out.Started = append(out.Started, monoflake.ID(t.ID).String())
	}
	b, _ := json.Marshal(out)
	return b
}
