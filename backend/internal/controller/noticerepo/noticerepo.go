// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package noticerepo is the repository of what tells people of an event: the
// emails, the pushes, the Slack posts and the add-ons' events.
package noticerepo

import (
	"context"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/agentlink"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// firstWait and mostWait space the reads of one that fails. An event is told
// once, so a read given up is a notice nobody gets; but a reader that waits
// longer than the bus does (5s) loses the events behind it.
const (
	firstWait = 50 * time.Millisecond
	mostWait  = 4 * time.Second
)

// New is repo, reading again what a lost connection kept from a notice.
func New(repo base.Repository) base.Repository {
	return &repository{Repository: repo}
}

type repository struct{ base.Repository }

// UntilRead is read, again while the database does not answer.
func UntilRead(ctx context.Context, read func() error) error {
	return agentlink.UntilRead(ctx, firstWait, mostWait, read)
}

func again[T any](ctx context.Context, read func() (T, error)) (v T, err error) {
	err = UntilRead(ctx, func() (err error) {
		v, err = read()
		return err
	})
	return v, err
}

func (r *repository) SystemGetWorkspace(ctx context.Context, id int64) (model.Workspace, error) {
	return again(ctx, func() (model.Workspace, error) { return r.Repository.SystemGetWorkspace(ctx, id) })
}

func (r *repository) SystemGetTask(ctx context.Context, id int64) (model.Task, error) {
	return again(ctx, func() (model.Task, error) { return r.Repository.SystemGetTask(ctx, id) })
}

func (r *repository) SystemGetMessage(ctx context.Context, id int64) (model.Message, error) {
	return again(ctx, func() (model.Message, error) { return r.Repository.SystemGetMessage(ctx, id) })
}

func (r *repository) SystemGetUser(ctx context.Context, id int64) (model.User, error) {
	return again(ctx, func() (model.User, error) { return r.Repository.SystemGetUser(ctx, id) })
}

func (r *repository) LatestOngoingAgentTasks(ctx context.Context, userID int64) (map[int64]int64, error) {
	return again(ctx, func() (map[int64]int64, error) { return r.Repository.LatestOngoingAgentTasks(ctx, userID) })
}

func (r *repository) GetSlackWorkspaceLink(ctx context.Context, workspaceID int64) (model.SlackWorkspaceLink, error) {
	return again(ctx, func() (model.SlackWorkspaceLink, error) {
		return r.Repository.GetSlackWorkspaceLink(ctx, workspaceID)
	})
}

func (r *repository) GetSlackTaskThreadByTask(ctx context.Context, taskID int64) (model.SlackTaskThread, error) {
	return again(ctx, func() (model.SlackTaskThread, error) { return r.Repository.GetSlackTaskThreadByTask(ctx, taskID) })
}

func (r *repository) ListPushSubscriptionsByUserAndWorkspace(ctx context.Context, userID, workspaceID int64) ([]model.PushSubscription, error) {
	return again(ctx, func() ([]model.PushSubscription, error) {
		return r.Repository.ListPushSubscriptionsByUserAndWorkspace(ctx, userID, workspaceID)
	})
}
