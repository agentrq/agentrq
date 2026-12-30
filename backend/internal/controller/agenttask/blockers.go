// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package agenttask

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/dataerr"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	modelMapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/schedule"
)

// MaxBlockers is how many tasks one task may wait on.
const MaxBlockers = 20

// waits refuses to have t wait on other tasks unless it has not started.
func waits(t entity.Task) error {
	if !entity.MayWait(t.Status) {
		return &entity.TaskBlockerError{Conflict: true, Message: "only a task that has not started can wait on other tasks; this one is " + t.Status}
	}
	return nil
}

// CheckBlockers is ids, each once, when t may wait on them all. from, when
// not 0, is the one workspace they may be in: an agent names only its own
// workspace's tasks.
func CheckBlockers(ctx context.Context, repo base.Repository, t entity.Task, from int64, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if err := waits(t); err != nil {
		return nil, err
	}
	// Each run of one is a task of its own, which would wait on nothing.
	if schedule.Repeats(t.CronSchedule) {
		return nil, &entity.TaskBlockerError{Message: "a repeating scheduled task cannot wait on other tasks"}
	}
	var once []int64
	for _, id := range ids {
		if !slices.Contains(once, id) {
			once = append(once, id)
		}
	}
	if len(once) > MaxBlockers {
		return nil, tooManyBlockers()
	}
	rows, err := repo.ListTaskRows(ctx, t.UserID, once)
	if err != nil {
		return nil, err
	}
	blockers := modelMapper.FromTaskModelsToTaskEntities(rows)
	for _, id := range once {
		i := slices.IndexFunc(blockers, func(b entity.Task) bool { return b.ID == id })
		switch {
		case from != 0 && (i < 0 || blockers[i].WorkspaceID != from):
			return nil, &entity.TaskBlockerError{Message: fmt.Sprintf("task %s is not in this workspace", monoflake.ID(id))}
		case i < 0:
			return nil, fmt.Errorf("task %s: %w", monoflake.ID(id), entity.ErrNotFound)
		case schedule.Repeats(blockers[i].CronSchedule):
			return nil, &entity.TaskBlockerError{Message: fmt.Sprintf("task %s is a repeating scheduled task, which no task can wait on: it never completes", monoflake.ID(id))}
		}
	}
	return once, nil
}

// ChangeBlockers adds and removes what t waits on, if it has not started.
// from is CheckBlockers'; it narrows only what is added.
func ChangeBlockers(ctx context.Context, repo base.Repository, t entity.Task, from int64, add, remove []int64) error {
	if len(add)+len(remove) == 0 {
		return &entity.TaskBlockerError{Message: "addTaskIds or removeTaskIds is required"}
	}
	if err := waits(t); err != nil {
		return err
	}
	for _, id := range add {
		if slices.Contains(remove, id) {
			return &entity.TaskBlockerError{Message: fmt.Sprintf("task %s is in both addTaskIds and removeTaskIds", monoflake.ID(id))}
		}
	}
	add, err := CheckBlockers(ctx, repo, t, from, add)
	if err != nil {
		return err
	}
	row := modelMapper.FromTaskEntityToTaskModel(t)
	row.IfStatus = t.Status
	err = repo.ChangeTaskBlockers(ctx, row, add, remove, MaxBlockers)
	var loop *dataerr.BlockerLoop
	switch {
	case errors.As(err, &loop):
		return blockerLoop(loop.Path)
	case errors.Is(err, dataerr.ErrTooManyBlockers):
		return tooManyBlockers()
	case errors.Is(err, dataerr.ErrVersionConflict):
		return &entity.TaskBlockerError{Conflict: true, Message: "the task's status changed meanwhile: only a task that has not started can wait on other tasks"}
	}
	return err
}

// CheckRepeats refuses to make a task that is linked to another repeat: a run
// is a task of its own, without the links.
func CheckRepeats(ctx context.Context, repo base.Repository, t entity.Task) error {
	blockedBy, blocks, err := repo.ListTaskBlockers(ctx, t.UserID, t.ID)
	if err != nil {
		return err
	}
	if len(blockedBy) > 0 {
		return &entity.TaskBlockerError{Conflict: true, Message: "a task that waits on others cannot repeat: remove its blockers first"}
	}
	if len(blocks) > 0 {
		return &entity.TaskBlockerError{Conflict: true, Message: "a task that others wait on cannot repeat: it would never complete"}
	}
	return nil
}

func tooManyBlockers() error {
	return &entity.TaskBlockerError{Message: fmt.Sprintf("a task can wait on at most %d others", MaxBlockers)}
}

func blockerLoop(path []int64) error {
	if len(path) == 2 {
		return &entity.TaskBlockerError{Conflict: true, Message: "a task cannot wait on itself"}
	}
	named := make([]string, len(path))
	for i, id := range path {
		named[i] = monoflake.ID(id).String()
	}
	return &entity.TaskBlockerError{Conflict: true, Message: "these tasks would wait on each other: " + strings.Join(named, " → ")}
}

// IsHeld reports whether a task waits on another that is not completed.
func (c Controller) IsHeld(ctx context.Context, taskID int64) (bool, error) {
	open, err := c.Repo.CountOpenBlockers(ctx, []int64{taskID})
	return open[taskID] > 0, err
}

// UpdateBlockerTaskIDs adds and removes what a task of the workspace's waits
// on, until it starts, and answers all it then waits on. It adds only tasks of
// the workspace, and removes any.
func (c Controller) UpdateBlockerTaskIDs(ctx context.Context, taskID int64, add, remove []int64) ([]entity.TaskBlocker, error) {
	m, err := c.task(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if err := ChangeBlockers(ctx, c.Repo, modelMapper.FromTaskModelToTaskEntity(m), c.workspaceID, add, remove); err != nil {
		return nil, err
	}
	c.blockersChanged(taskID)
	return c.BlockedBy(ctx, taskID)
}

// BlockedBy is the tasks a task waits on, the first linked first.
func (c Controller) BlockedBy(ctx context.Context, taskID int64) ([]entity.TaskBlocker, error) {
	blockedBy, _, err := c.Repo.ListTaskBlockers(ctx, c.uid(), taskID)
	return modelMapper.FromTaskModelsToTaskBlockerEntities(blockedBy), err
}

// blockersChanged announces the agent's change of what a task waits on.
func (c Controller) blockersChanged(taskID int64) {
	c.PubSub.Publish(context.Background(), pubsub.PublishRequest{
		PubSubID: entity.PubSubTopicCRUD,
		Event: entity.CRUDEvent{
			Action:       entity.ActionTaskBlockersUpdate,
			WorkspaceID:  c.workspaceID,
			UserID:       c.uid(),
			ResourceType: entity.ResourceTask,
			ResourceID:   taskID,
			Actor:        entity.ActorAgent,
			Origin:       entity.OriginMCP,
		},
	})
}
