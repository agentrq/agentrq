// Copyright 2027 Contextual, Inc. https://agentrq.com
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

func FromHTTPRequestToUpdateBlockerTaskIDsRequestEntity(c fiber.Ctx) *entity.UpdateBlockerTaskIDsRequest {
	var payload view.UpdateBlockerTaskIDsRequest
	if err := json.Unmarshal(c.BodyRaw(), &payload); err != nil {
		return nil
	}
	workspaceID := monoflake.IDFromBase62(c.Params("id")).Int64()
	taskID := monoflake.IDFromBase62(c.Params("taskID")).Int64()
	add, addOK := FromTaskIDViewsToTaskIDs(payload.AddTaskIDs)
	remove, removeOK := FromTaskIDViewsToTaskIDs(payload.RemoveTaskIDs)
	if workspaceID == 0 || taskID == 0 || !addOK || !removeOK {
		return nil
	}
	return &entity.UpdateBlockerTaskIDsRequest{WorkspaceID: workspaceID, TaskID: taskID, AddTaskIDs: add, RemoveTaskIDs: remove}
}

func FromUpdateBlockerTaskIDsResponseEntityToHTTPResponse(rs *entity.UpdateBlockerTaskIDsResponse) []byte {
	payload, _ := json.Marshal(view.UpdateBlockerTaskIDsResponse{
		Task:      FromEntityTaskToView(rs.Task),
		BlockedBy: fromTaskBlockerEntitiesToViews(rs.BlockedBy),
		Blocks:    fromTaskBlockerEntitiesToViews(rs.Blocks),
	})
	return payload
}

// FromTaskIDViewsToTaskIDs is the ids as they are kept; false when one of them
// is none.
func FromTaskIDViewsToTaskIDs(ids []string) ([]int64, bool) {
	var out []int64
	for _, s := range ids {
		id := monoflake.IDFromBase62(s).Int64()
		if id == 0 {
			return nil, false
		}
		out = append(out, id)
	}
	return out, true
}

func fromTaskBlockerEntitiesToViews(es []entity.TaskBlocker) []view.TaskBlocker {
	vs := make([]view.TaskBlocker, len(es))
	for i, e := range es {
		vs[i] = view.TaskBlocker{ID: monoflake.ID(e.TaskID).String(), WorkspaceID: monoflake.ID(e.WorkspaceID).String(), Title: e.Title, Status: e.Status}
	}
	return vs
}
