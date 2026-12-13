// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/gofiber/fiber/v3"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// offByDefault is the block an add-on without defaults is seeded with.
var offByDefault = []byte("enabled: false\n")

// withAddOnDefaults lays each add-on's defaults under the config, so its
// block is seeded, and listed on the admin's config page, like core's.
func withAddOnDefaults(c config.Service) (config.Service, error) {
	all := addon.Registered()
	if len(all) == 0 {
		return c, nil
	}
	// Before seeding: an add-on's defaults would be merged into the block.
	if err := checkAddOnBlocks(); err != nil {
		return nil, err
	}
	blocks := make(map[string][]byte, len(all))
	for _, a := range all {
		blocks[a.Block] = offByDefault
		if a.Defaults != nil {
			blocks[a.Block] = a.Defaults
		}
	}
	return config.Defaults(c, blocks)
}

// addOnModels are the add-ons' tables, migrated whether an add-on is on or
// not, so turning it on needs no migration.
func addOnModels() []any {
	var models []any
	for _, a := range addon.Registered() {
		models = append(models, a.Models...)
	}
	return models
}

// serviceBlocks are the blocks the services they configure read themselves.
var serviceBlocks = []string{"artifacts", "postgres", "pubsub", "s3", "sqlite"}

// checkAddOnBlocks refuses an add-on that reads a block core or a service
// reads.
func checkAddOnBlocks() error {
	core := coreBlocks(&Config{})
	for _, a := range addon.Registered() {
		if _, ok := core[a.Block]; ok || slices.Contains(serviceBlocks, a.Block) {
			return fmt.Errorf("add-on %s reads %s, one of the server's own blocks", a.Name, a.Block)
		}
	}
	return nil
}

// checkAddOns refuses a config an add-on would not start with, or one that
// reads a block core or a service reads. It runs on every save and at start.
func checkAddOns(c config.Service) error {
	if err := checkAddOnBlocks(); err != nil {
		return err
	}
	for _, a := range addon.Registered() {
		if _, err := addon.Enabled(c, a); err != nil {
			return err
		}
		if a.Check != nil {
			if err := a.Check(c); err != nil {
				return err
			}
		}
	}
	return nil
}

// builtAddOn is an add-on that is on, and its parts.
type builtAddOn struct {
	name  string
	parts addon.Parts
}

// buildAddOns builds the add-ons that are on, once the config passes their
// checks: one stored before an add-on was linked was never checked for it.
func buildAddOns(c config.Service, h addon.Host) ([]builtAddOn, error) {
	if err := checkAddOns(c); err != nil {
		return nil, err
	}
	var built []builtAddOn
	for _, a := range addon.Registered() {
		// checkAddOns read it already.
		if on, _ := addon.Enabled(c, a); !on {
			continue
		}
		parts, err := a.Build(h)
		if err != nil {
			return nil, fmt.Errorf("add-on %s: %w", a.Name, err)
		}
		built = append(built, builtAddOn{name: a.Name, parts: parts})
		zlog.Info().Str("addon", a.Name).Msg("[app] add-on on")
	}
	return built, nil
}

// addOnHost is what the add-ons are built from: the server's services, and
// the checks its own routes make.
func addOnHost(cfg Config, db func(context.Context) *gorm.DB, nextID func() int64, workspaces crud.Controller) addon.Host {
	return addon.Host{
		Config: cfg.ConfigSvc, DB: db, NextID: nextID, Origin: cfg.App.BaseURL,
		UserID: signedInUserID, CanOpenWorkspace: workspaceOpener(workspaces),
	}
}

// signedInUserID is the id the signed-in middleware leaves on the request.
func signedInUserID(c fiber.Ctx) string {
	id, _ := c.Locals("user_id").(string)
	return id
}

// workspaceOpener checks access to a workspace as the server's own routes
// do: owned, shared with the user's team, or a fork of either.
func workspaceOpener(workspaces crud.Controller) func(context.Context, string, int64) error {
	return func(ctx context.Context, userID string, workspaceID int64) error {
		_, err := workspaces.GetWorkspace(ctx, entity.GetWorkspaceRequest{ID: workspaceID, UserID: userID})
		return err
	}
}

// addOnNames are the names of the add-ons that are on, which the web app
// shows.
func addOnNames(built []builtAddOn) []string {
	names := make([]string, 0, len(built))
	for _, b := range built {
		names = append(names, b.name)
	}
	return names
}

// addOnRoutes are the add-ons' routes, which the API adds after all of its
// own: a path or middleware of an add-on's never takes over a core route.
func addOnRoutes(built []builtAddOn) []func(fiber.Router) {
	var routes []func(fiber.Router)
	for _, b := range built {
		if b.parts.Routes != nil {
			routes = append(routes, b.parts.Routes)
		}
	}
	return routes
}

// addOnStopTimeout bounds the wait for the add-ons that started when a later
// one fails to.
const addOnStopTimeout = 10 * time.Second

// startAddOns starts the add-ons' background work, until ctx ends. When one
// fails to start, it cancels ctx and waits for those started before it, so
// none is left running behind a server that did not start.
func startAddOns(ctx context.Context, cancel context.CancelFunc, built []builtAddOn) error {
	for i, b := range built {
		if b.parts.Start == nil {
			continue
		}
		if err := b.parts.Start(ctx); err != nil {
			err = fmt.Errorf("add-on %s: %w", b.name, err)
			cancel()
			stopCtx, stopCancel := context.WithTimeout(context.Background(), addOnStopTimeout)
			defer stopCancel()
			return errors.Join(err, stopAddOns(stopCtx, built[:i]))
		}
	}
	return nil
}

// stopAddOns waits for the add-ons' background work, within ctx.
func stopAddOns(ctx context.Context, built []builtAddOn) error {
	var errs []error
	for _, b := range built {
		if b.parts.Stop == nil {
			continue
		}
		if err := b.parts.Stop(ctx); err != nil {
			errs = append(errs, fmt.Errorf("add-on %s: %w", b.name, err))
		}
	}
	return errors.Join(errs...)
}
