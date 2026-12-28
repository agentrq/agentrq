// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"
)

// homeCRUD runs a CRUD event's in-memory consumers, apply, on its account's
// owner: the notifier reads the CRUD topic, to send what is made here for an
// account owned elsewhere, and runs apply on what another instance sent for
// an account owned here. Every other consumer runs where the event was made,
// once.
func (n *clusterNode) homeCRUD(topic pubsub.Service, apply func(context.Context, entity.CRUDEvent)) error {
	return n.notify.HomeCRUD(topic, apply)
}

// supervisorListens is the supervisor's listens to tasks, as
// livestream.NotifyTaskListeners tells them.
type supervisorListens interface {
	Listening() bool
	TaskChanged(workspaceID, taskID, delegatedByWorkspaceID int64)
}

// turnEnder is the MCP manager, as a change made on another instance ends a
// turn that runs here.
type turnEnder interface {
	EndTurn(ctx context.Context, workspaceID int64, userID string, taskID int64)
}

// crudInMemory runs the CRUD consumers that hold state in this instance's
// memory: the supervisor's listens, allow-all, the turn and the requests of a
// task that was closed or deleted.
func crudInMemory(repo base.Repository, listens supervisorListens, servers interface {
	outstandingAllower
	livestream.RequestRefuser
	turnEnder
}) func(context.Context, entity.CRUDEvent) {
	return func(ctx context.Context, event entity.CRUDEvent) {
		livestream.NotifyTaskListeners(ctx, repo, listens, event)
		allowWhenAllowAll(ctx, servers, event)
		if event.Action == entity.ActionTaskUpdate && event.StatusChanged {
			servers.EndTurn(ctx, event.WorkspaceID, monoflake.ID(event.UserID).String(), event.ResourceID)
		}
		livestream.RefuseClosedTaskRequests(ctx, repo, servers, event)
	}
}
