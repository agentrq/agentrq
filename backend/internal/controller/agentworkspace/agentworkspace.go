// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package agentworkspace is what a workspace's agent reads and writes of the
// workspace itself over MCP: its memory, its notes and mission, and the
// events it publishes.
package agentworkspace

import (
	"context"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// Deps is what every workspace's controller shares.
type Deps struct {
	Repo   base.Repository
	IDs    idgen.Service
	PubSub pubsub.Service
	// Changed hears of each memory saved or deleted, by its owner, for the
	// workspace's git sync. Nil hears nothing.
	Changed func(ctx context.Context, userID int64)
}

// Controller is one workspace's, as its agent reads and writes it.
type Controller struct {
	Deps
	workspaceID int64
	// contentID is the workspace whose memory this one uses: its parent, for
	// a fork.
	contentID int64
	owner     string
	// started is the workspace as it was read when its server started, for
	// when it cannot be read again.
	started model.Workspace
}

// New is workspaceID's controller, for the workspace owned by owner whose
// content is contentID's.
func New(d Deps, workspaceID, contentID int64, owner string, started model.Workspace) Controller {
	return Controller{Deps: d, workspaceID: workspaceID, contentID: contentID, owner: owner, started: started}
}

func (c Controller) uid() int64 { return monoflake.IDFromBase62(c.owner).Int64() }
