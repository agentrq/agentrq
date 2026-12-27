// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package agentworkspace is what a workspace's agent reads and writes of the
// workspace itself over MCP: its memory, its notes and mission, and the
// events it publishes.
package agentworkspace

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
)

// Deps is what every workspace's controller shares.
type Deps struct {
	Repo base.Repository
	IDs  idgen.Service
	// Events makes what an event the agent publishes sets off.
	Events interface {
		Publish(ev entity.EventPublishedPayload) error
	}
	// Changed hears of each memory saved or deleted, by its owner, for the
	// workspace's git sync. Nil hears nothing.
	Changed func(ctx context.Context, userID int64)
	// Texts are the missions and notes add-ons give the agent in place of
	// the workspace's own, by the workspace whose content it is; nil gives
	// none.
	Texts func(ctx context.Context, workspaceID int64) ([]addon.WorkspaceText, error)
	// SharedMemory lets the agent read other workspaces' memory beside its
	// own, as an add-on gives it, such as its team workspace's members';
	// nil, none.
	SharedMemory *addon.WorkspaceMemory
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

// Supervisor is whether the workspace is its account's supervisor or a fork of
// it, as it is now. One that cannot be read is not.
func (c Controller) Supervisor(ctx context.Context) bool {
	ok, err := c.Repo.IsSupervisorWorkspace(ctx, c.workspaceID, c.uid())
	return err == nil && ok
}

// Writable is entity.ErrWorkspaceArchived when the workspace is archived, as
// it is now: it takes no question, memory change or approval, and reading
// goes on. One that cannot be read is archived if it was when its server
// started, or if the server has been told so since.
func (c Controller) Writable(ctx context.Context, toldArchived bool) error {
	w, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		w = c.started
	}
	if w.ArchivedAt != nil || err != nil && toldArchived {
		return entity.ErrWorkspaceArchived
	}
	return nil
}

// Rules are the workspace's auto-allow rules as stored now.
func (c Controller) Rules(ctx context.Context) ([]string, error) {
	w, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		return nil, err
	}
	var rules []string
	if len(w.AutoAllowedTools) > 0 {
		_ = json.Unmarshal(w.AutoAllowedTools, &rules)
	}
	return rules, nil
}

// Archived is whether the workspace is archived now, and when it was last taken
// out of the archive, zero for never. Unlike Writable it says when the
// workspace cannot be read: an approval waits for a better read.
func (c Controller) Archived(ctx context.Context) (now bool, until time.Time, err error) {
	w, err := c.Repo.SystemGetWorkspace(ctx, c.workspaceID)
	if err != nil {
		return false, time.Time{}, err
	}
	if w.UnarchivedAt != nil {
		until = *w.UnarchivedAt
	}
	return w.ArchivedAt != nil, until, nil
}

// Resolve reads the workspace an MCP server is being built for, and
// returns it with the account it belongs to and the workspace whose memory,
// skills, site shares and attachment files it uses — its parent, for a fork.
// A fork's parent never changes, so this is resolved once per server. A
// workspace that cannot be read is taken to be userID's, and its own.
func Resolve(ctx context.Context, repo base.Repository, workspaceID int64, userID string) (model.Workspace, string, int64) {
	w, err := repo.SystemGetWorkspace(ctx, workspaceID)
	if err != nil {
		return w, userID, workspaceID
	}
	return w, monoflake.ID(w.UserID).String(), w.ContentID()
}
