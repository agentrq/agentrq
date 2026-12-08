// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package extension is where an edition adds to the core server.
//
// Core reads the registry and never imports an edition: the commercial
// edition's entry file (cmd/server/commercial.go, built with -tags commercial)
// fills it before main runs. The open-source edition registers nothing, and an
// empty registry changes nothing core does and costs nothing on any path.
package extension

import (
	"context"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	"github.com/agentrq/agentrq/backend/internal/controller/event"
	"github.com/agentrq/agentrq/backend/internal/controller/livestream"
	mcpctl "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/api"
	"github.com/agentrq/agentrq/backend/internal/handler/coremcp"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

// OpenSource is the edition's name when none registers itself.
const OpenSource = "open-source"

// Edition is what an edition adds to the core server.
type Edition struct {
	// Name is the edition's name.
	Name string
	// Models are the edition's tables, migrated with core's.
	Models []any
	// Blocks are the top-level config blocks the edition reads.
	Blocks []string
	// Check refuses a config the edition would not start with.
	Check func(c config.Service) error
	// Hooks run in the repository's transactions.
	Hooks base.Hooks
	// Build is the edition's parts on core's services.
	Build func(c Core) (Parts, error)
}

// Core is what the server builds an edition's parts from.
type Core struct {
	Config config.Service
	DB     dbconn.DBConn
	Repo   base.Repository
	IDs    idgen.Service
	PubSub pubsub.Service
	Bus    *eventbus.Bus
	// Origin is the web app's, which the edition's links start with.
	Origin string
}

// Parts are what an edition adds to core's controllers. Their zero value
// adds nothing.
type Parts struct {
	// Messages hears each task message saved.
	Messages crud.MessageObserver
	// Follower hears what repository calls change in the edition's rows.
	Follower base.Follower
	// Triggers is the edition's other target for event triggers.
	Triggers crud.TriggerTargets
	// TeamProjects is whether teams say they may have projects.
	TeamProjects bool
	// IssueKeys is whether teams have issue keys, on or off: without it a
	// team names neither its key nor whether it may have projects.
	IssueKeys bool
	// Serve is what needs core's controllers built; nil adds nothing.
	Serve func(s Services) Served
}

// Services are core's controllers an edition's parts serve with.
type Services struct {
	Tasks interface {
		CreateTaskStoring(ctx context.Context, req entity.CreateTaskRequest, store crud.TaskStore) (*entity.CreateTaskResponse, error)
	}
	Teams interface {
		ListTeams(ctx context.Context, userID int64) ([]entity.Team, error)
		ListShares(ctx context.Context, userID, workspaceID int64) ([]entity.WorkspaceShare, error)
	}
	Agents interface {
		Names(ctx context.Context, agentIDs, modelIDs []int64) (agents, models map[int64]string, err error)
	}
}

// Served is what an edition adds once core's controllers are built. Its
// zero value adds nothing.
type Served struct {
	// Targets creates the work of triggers into the edition's other target.
	Targets event.TargetCreator
	// Live tells open pages of the edition's changes.
	Live livestream.Publisher
	// Workspace extends each workspace's MCP server; nil adds nothing.
	Workspace func(s *mcpctl.WorkspaceServer)
	// CoreMCP extends the account's MCP server; nil adds nothing.
	CoreMCP func(h coremcp.Host) coremcp.Extension
	// API extends the REST API.
	API api.Extension
}

// Registry is the edition the server runs.
type Registry struct {
	edition Edition
}

var std Registry

// Default is the registry the server reads.
func Default() *Registry { return &std }

// Register makes e the server's edition.
func (r *Registry) Register(e Edition) { r.edition = e }

// Edition is the edition's name: OpenSource unless one registered.
func (r *Registry) Edition() string {
	if r.edition.Name == "" {
		return OpenSource
	}
	return r.edition.Name
}

// Models are the edition's tables.
func (r *Registry) Models() []any { return r.edition.Models }

// Blocks are the config blocks the edition reads.
func (r *Registry) Blocks() []string { return r.edition.Blocks }

// Hooks are the edition's repository hooks.
func (r *Registry) Hooks() base.Hooks { return r.edition.Hooks }

// Check refuses a config the edition would not start with.
func (r *Registry) Check(c config.Service) error {
	if r.edition.Check == nil {
		return nil
	}
	return r.edition.Check(c)
}

// Build is the edition's parts; none without an edition.
func (r *Registry) Build(c Core) (Parts, error) {
	if r.edition.Build == nil {
		return Parts{}, nil
	}
	return r.edition.Build(c)
}

// Served is what the parts add on core's controllers; nothing without them.
func (p Parts) Served(s Services) Served {
	if p.Serve == nil {
		return Served{}
	}
	return p.Serve(s)
}
