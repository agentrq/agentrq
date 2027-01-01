// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// maxPausedTasks is how many paused tasks are listed, and started, at once.
const maxPausedTasks = 500

// PausedTaskController is about the work of people who left an account, which
// waits until an admin of it starts it again. Whether somebody is one is the
// caller's to ask.
type PausedTaskController interface {
	ListPausedTasks(ctx context.Context, req entity.ListPausedTasksRequest) (*entity.ListPausedTasksResponse, error)
	StartPausedTasks(ctx context.Context, req entity.StartPausedTasksRequest) (*entity.StartPausedTasksResponse, error)
	CountPausedTasks(ctx context.Context, accountID int64) (int64, error)
	// The event triggers and workflow steps, which pause as schedules do.
	ListPausedWork(ctx context.Context, req entity.ListPausedWorkRequest) (*entity.ListPausedWorkResponse, error)
	StartPausedWork(ctx context.Context, req entity.StartPausedWorkRequest) (*entity.StartPausedWorkResponse, error)
	CountPausedAutomations(ctx context.Context, accountID int64) (int64, error)
}

func (c *controller) CountPausedTasks(ctx context.Context, accountID int64) (int64, error) {
	return c.repository.CountPausedTasks(ctx, accountID)
}

// ListPausedTasks lists the account's paused tasks with who made each and who
// changed it last. Somebody whose account is gone has an id alone.
func (c *controller) ListPausedTasks(ctx context.Context, req entity.ListPausedTasksRequest) (*entity.ListPausedTasksResponse, error) {
	accountID := monoflake.IDFromBase62(req.UserID).Int64()
	total, err := c.repository.CountPausedTasks(ctx, accountID)
	if err != nil {
		return nil, err
	}
	rows, err := c.repository.ListPausedTasks(ctx, accountID, maxPausedTasks)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, t := range rows {
		ids = append(ids, t.MadeFor(), t.ChangedForUserID)
	}
	users, err := c.repository.SystemListUsers(ctx, ids)
	if err != nil {
		return nil, err
	}
	people := map[int64]entity.PausedTaskPerson{}
	for _, u := range users {
		people[u.ID] = entity.PausedTaskPerson{ID: u.ID, Name: u.Name, Email: u.Email}
	}
	person := func(id int64) entity.PausedTaskPerson {
		if p, ok := people[id]; ok {
			return p
		}
		return entity.PausedTaskPerson{ID: id}
	}
	rs := &entity.ListPausedTasksResponse{Total: total}
	for _, t := range rows {
		rs.Tasks = append(rs.Tasks, entity.PausedTask{Task: modelMapper.FromTaskModelToTaskEntity(t.Task), PausedAt: t.PausedAt,
			MadeBy: person(t.MadeFor()), ChangedBy: person(t.ChangedForUserID)})
	}
	return rs, nil
}

// startAgain is the schedule of a task paused at paused, and when it is due,
// started again now. due is what was noted for it.
func startAgain(cronSchedule string, due int64, paused, now time.Time) (string, int64) {
	if schedule.Repeats(cronSchedule) {
		return cronSchedule, schedule.DueAt(cronSchedule, now)
	}
	// None noted, or a minute that is not this schedule's: an older server wrote
	// it just before the pause, as a running one notes it within a minute.
	if due == 0 || schedule.DueAt(cronSchedule, time.Unix(due, 0)) != due {
		due = schedule.DueAt(cronSchedule, paused)
	}
	if due > now.Unix() {
		return cronSchedule, due
	}
	return schedule.Once(now.Add(time.Minute))
}

// StartPausedTasks starts the tasks it is given again, or as many as one call
// takes when it is to start all, as req.PersonID's from then on. A repeating
// schedule goes on with its next minute, as none that passed is made up for; one
// that was to run once, at a time now past, runs a minute from now.
func (c *controller) StartPausedTasks(ctx context.Context, req entity.StartPausedTasksRequest) (*entity.StartPausedTasksResponse, error) {
	accountID := monoflake.IDFromBase62(req.UserID).Int64()
	ids := req.TaskIDs
	if req.All {
		rows, err := c.repository.ListPausedTasks(ctx, accountID, maxPausedTasks)
		if err != nil {
			return nil, err
		}
		ids = nil
		for _, t := range rows {
			ids = append(ids, t.ID)
		}
	}
	now := time.Now()
	started, err := c.repository.StartPausedTasks(ctx, accountID, monoflake.IDFromBase62(req.PersonID).Int64(), ids, now, func(cronSchedule string, dueAt int64, paused time.Time) (string, int64) {
		return startAgain(cronSchedule, dueAt, paused, now)
	})
	if err != nil {
		return nil, err
	}
	rs := &entity.StartPausedTasksResponse{}
	for _, t := range started {
		c.emitEvent(ctx, entity.CRUDEvent{Action: entity.ActionTaskUpdate, WorkspaceID: t.WorkspaceID, UserID: t.UserID,
			ResourceType: entity.ResourceTask, ResourceID: t.ID, Actor: entity.ActorHuman, StatusChanged: true})
		rs.Tasks = append(rs.Tasks, modelMapper.FromTaskModelToTaskEntity(t))
	}
	// They are started: a count that fails only leaves it out.
	if err := c.countWaitingOn(ctx, rs.Tasks); err != nil {
		zlog.Warn().Err(err).Msg("could not count what the started tasks wait on")
	}
	return rs, nil
}
