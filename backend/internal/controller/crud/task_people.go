// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"slices"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/storedlink"
	"github.com/mustafaturan/monoflake"
)

// GetTaskPeople names the people one of the account's tasks names: who created
// it, wrote in it, answered its cards or changed its status. Only ids the
// task itself holds are named, so nobody is looked up by an id of the
// asker's choosing.
func (c *controller) GetTaskPeople(ctx context.Context, req entity.GetTaskPeopleRequest) (*entity.GetTaskPeopleResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	t, err := c.repository.GetTaskRow(ctx, req.WorkspaceID, req.TaskID, uid)
	if err != nil {
		return nil, err
	}
	ids, err := c.repository.ListTaskPersonIDs(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	if t.CreatedByUserID != 0 {
		ids = append(ids, t.CreatedByUserID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	named, err := c.peopleByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	people := make([]entity.TaskPerson, len(ids))
	for i, id := range ids {
		u, ok := named[id]
		people[i] = entity.TaskPerson{ID: id, Name: u.Name, Picture: storedlink.Read(u.Picture), Former: !ok}
	}
	return &entity.GetTaskPeopleResponse{People: people}, nil
}

// peopleByID reads the accounts of ids. A deleted one is not there: nothing of
// its person is left to show.
func (c *controller) peopleByID(ctx context.Context, ids []int64) (map[int64]model.User, error) {
	users, err := c.repository.SystemListUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]model.User, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}
	return byID, nil
}
