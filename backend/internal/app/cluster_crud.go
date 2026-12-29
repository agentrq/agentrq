// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/clusternotify"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/terminaltext"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/mustafaturan/monoflake"
)

// homeCRUD routes changes to the account's owner and machine revocations
// to every instance that could still hold the socket.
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
}, machines *machine.Registry, texts *terminaltext.Store) func(context.Context, entity.CRUDEvent) {
	return func(ctx context.Context, event entity.CRUDEvent) {
		if clusternotify.RevokesMachine(event) {
			machines.Drop(event.ResourceID)
			texts.DropMachine(event.ResourceID)
			return
		}
		livestream.NotifyTaskListeners(ctx, repo, listens, event)
		allowWhenAllowAll(ctx, servers, event)
		if event.Action == entity.ActionTaskUpdate && event.StatusChanged {
			servers.EndTurn(ctx, event.WorkspaceID, monoflake.ID(event.UserID).String(), event.ResourceID)
		}
		livestream.RefuseClosedTaskRequests(ctx, repo, servers, event)
	}
}
