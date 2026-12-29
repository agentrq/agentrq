// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package noticerepo is the repository of what tells people of an event: the
// emails, the pushes, the Slack posts and the add-ons' events.
package noticerepo

import (
	"context"
	"errors"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// Buffer is how many events wait for a reader of the bus that reads again: the
// bus drops one not taken within seconds.
const Buffer = 1024

// firstWait and mostWait space the reads of one that fails, and eventWait is
// how long after an event is taken up they go on: longer than a database takes to
// restart or fail over.
const (
	firstWait = 50 * time.Millisecond
	mostWait  = 2 * time.Second
	eventWait = 10 * time.Minute
)

type untilKey struct{}

// Event is ctx for telling of one event: it is told once, so its reads are made
// again while the database does not answer. Those of any other ctx are not, as
// somebody waits for them.
func Event(ctx context.Context) context.Context {
	return context.WithValue(ctx, untilKey{}, time.Now().Add(eventWait))
}

// New is repo, reading again what it is asked with Event's ctx.
func New(repo base.Repository) base.Repository {
	return &repository{Repository: repo}
}

type repository struct{ base.Repository }

// Read is read's answer, made again if ctx is Event's.
func Read[T any](ctx context.Context, read func() (T, error)) (T, error) {
	until, _ := ctx.Value(untilKey{}).(time.Time)
	for wait := firstWait; ; wait = min(2*wait, mostWait) {
		v, err := read()
		if err == nil || errors.Is(err, base.ErrNotFound) || time.Now().Add(wait).After(until) {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, err
		case <-time.After(wait):
		}
	}
}

func (r *repository) SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error) {
	return Read(ctx, func() (model.Workspace, error) { return r.Repository.SystemGetWorkspace(ctx, id) })
}

func (r *repository) SystemGetTask(ctx context.Context, id int64) (model.Task, error) {
	return Read(ctx, func() (model.Task, error) { return r.Repository.SystemGetTask(ctx, id) })
}

func (r *repository) SystemGetMessage(ctx context.Context, id int64) (model.Message, error) {
	return Read(ctx, func() (model.Message, error) { return r.Repository.SystemGetMessage(ctx, id) })
}

func (r *repository) SystemGetUser(ctx context.Context, id int64) (model.User, error) {
	return Read(ctx, func() (model.User, error) { return r.Repository.SystemGetUser(ctx, id) })
}

func (r *repository) LatestOngoingAgentTasks(ctx context.Context, userID int64) (map[int64]int64, error) {
	return Read(ctx, func() (map[int64]int64, error) { return r.Repository.LatestOngoingAgentTasks(ctx, userID) })
}

func (r *repository) GetSlackWorkspaceLink(ctx context.Context, workspaceID int64) (model.SlackWorkspaceLink, error) {
	return Read(ctx, func() (model.SlackWorkspaceLink, error) {
		return r.Repository.GetSlackWorkspaceLink(ctx, workspaceID)
	})
}

func (r *repository) GetSlackTaskThreadByTask(ctx context.Context, taskID int64) (model.SlackTaskThread, error) {
	return Read(ctx, func() (model.SlackTaskThread, error) { return r.Repository.GetSlackTaskThreadByTask(ctx, taskID) })
}

func (r *repository) ListPushSubscriptionsByUserAndWorkspace(ctx context.Context, userID, workspaceID int64) ([]model.PushSubscription, error) {
	return Read(ctx, func() ([]model.PushSubscription, error) {
		return r.Repository.ListPushSubscriptionsByUserAndWorkspace(ctx, userID, workspaceID)
	})
}
