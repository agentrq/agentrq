// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package region decides whether the server may run in the region it is told
// it is in, and says which regions there are.
package region

import (
	"context"
	"fmt"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/region"
)

// ErrChanged is a server with accounts told it is in another region.
const ErrChanged err = "it already has accounts, so its region can't change: set it back"

type (
	// Store keeps the region the server last ran as.
	Store interface {
		Recorded(ctx context.Context) (string, error)
		Record(ctx context.Context, id string) error
		HasAccounts(ctx context.Context) (bool, error)
	}

	// Controller is the server's regions.
	Controller interface {
		// Check refuses regions the server could not start with.
		Check(ctx context.Context, c region.Config) error
		// Start runs the server in c's regions, once they pass Check.
		Start(ctx context.Context, c region.Config) error
		// Record remembers the region the server started in. Called once it
		// listens: a start that failed must not fix a mistaken region.
		Record(ctx context.Context) error
		// Regions are those the server started with.
		Regions() entity.Regions
	}

	controller struct {
		store   Store
		regions entity.Regions
	}
)

// New returns the controller, with no regions until Start.
func New(store Store) Controller { return &controller{store: store} }

func (c *controller) Check(ctx context.Context, cfg region.Config) error {
	if err := region.Check(cfg); err != nil {
		return err
	}
	if !cfg.Enabled() {
		return nil
	}
	was, err := c.store.Recorded(ctx)
	if err != nil || was == "" || was == cfg.Current {
		return err
	}
	has, err := c.store.HasAccounts(ctx)
	if err != nil || !has {
		return err
	}
	return fmt.Errorf("AGENTRQ_REGION is %q, but this server ran in region %q: %w", cfg.Current, was, ErrChanged)
}

func (c *controller) Start(ctx context.Context, cfg region.Config) error {
	if err := c.Check(ctx, cfg); err != nil {
		return err
	}
	if !cfg.Enabled() {
		return nil
	}
	c.regions = entity.Regions{Current: cfg.Current, List: make([]entity.Region, len(cfg.List))}
	for i, r := range cfg.List {
		c.regions.List[i] = entity.Region{ID: r.ID, Name: r.Name}
	}
	return nil
}

func (c *controller) Record(ctx context.Context) error {
	if c.regions.Current == "" {
		// With no regions and no accounts, the last one is forgotten: those
		// who sign up from here on never belonged to it.
		was, err := c.store.Recorded(ctx)
		if err != nil || was == "" {
			return err
		}
		has, err := c.store.HasAccounts(ctx)
		if err != nil || has {
			return err
		}
	}
	return c.store.Record(ctx, c.regions.Current)
}

func (c *controller) Regions() entity.Regions { return c.regions }
